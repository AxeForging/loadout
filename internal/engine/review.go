package engine

import (
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/store"
)

// Review says what the plan's changes let run or allow that wasn't so before,
// judged on what is written and what is on disk now. Without
// OverwriteConflicts, what only a forced plan would add is marked
// OnlyIfReplaced.
func (p *Plan) Review() []review.Notice {
	out := p.reviewItems(func(it Item) bool { return !it.blocked() || p.OverwriteConflicts })
	if p.OverwriteConflicts {
		return out
	}
	for _, n := range p.reviewItems(Item.blocked) {
		n.OnlyIfReplaced = true
		out = append(out, n)
	}
	return out
}

func (p *Plan) reviewItems(wanted func(Item) bool) []review.Notice {
	type place struct {
		artifact string
		agent    domain.AgentID
	}
	facts := map[place]review.Facts{}
	var order []place
	hooks := map[place]bool{}
	for _, it := range p.Items {
		if it.Op == OpNoop || !wanted(it) {
			continue
		}
		at := place{it.Artifact.ID, it.Agent}
		if _, seen := facts[at]; !seen {
			order = append(order, at)
			facts[at] = nil
		}
		if it.Artifact.Kind == domain.KindHook {
			hooks[at] = true
			continue
		}
		then := it.Fragment
		if it.Merge == adapter.MergeJSON {
			// A part of an entry says little: look at the whole result.
			then, _ = it.merge(it.seen.data)
			facts[at] = append(facts[at], review.Change(then, it.seen.data)...)
			continue
		}
		facts[at] = append(facts[at], targetFacts(it, then).NotIn(targetFacts(it, it.seen.data))...)
	}
	// A hook is a script and the setting that calls it: when either changes,
	// the setting says what runs and when.
	for _, it := range p.Items {
		at := place{it.Artifact.ID, it.Agent}
		if hooks[at] && it.Merge == adapter.MergeJSON {
			facts[at] = append(facts[at], review.JSON(it.Fragment)...)
		}
	}

	var out []review.Notice
	for _, at := range order {
		kind, readAt := "", ""
		for _, it := range p.Items {
			if it.Artifact.ID == at.artifact {
				kind, readAt = string(it.Artifact.Kind), it.readAt
				break
			}
		}
	next:
		for _, n := range review.Readable(facts[at].Notices(at.artifact, kind), readAt) {
			for i := range out { // the same on several agents is one line
				if out[i].Artifact == n.Artifact && out[i].Does == n.Does && out[i].What == n.What {
					out[i].Agents = append(out[i].Agents, string(at.agent))
					continue next
				}
			}
			n.Agents = []string{string(at.agent)}
			out = append(out, n)
		}
	}
	return out
}

// Review says which protection an uninstall takes away. install is what a
// switch puts in at the same time, or nil.
func (rp *RemovalPlan) Review(install *Plan) []review.Notice {
	var stays review.Facts
	if install != nil {
		for _, it := range install.Items {
			if it.Merge == adapter.MergeJSON {
				stays = append(stays, review.JSON(it.Fragment)...)
			}
		}
	}
	var out []review.Notice
	for _, it := range rp.Items {
		if it.Merge != adapter.MergeJSON {
			continue
		}
		left := append(review.JSON(it.Desired), stays...)
		for _, n := range left.Lost(review.JSON(it.Current)).Notices(it.Artifact.ID, string(it.Artifact.Kind)) {
			n.Agents = []string{string(it.Agent)}
			out = append(out, n)
		}
	}
	return out
}

func targetFacts(it Item, raw []byte) review.Facts {
	switch {
	case it.Merge == adapter.MergeJSON:
		return review.JSON(raw)
	case it.Merge != adapter.MergeReplace || raw == nil:
		return nil
	case it.Artifact.Kind == domain.KindSkill:
		_, inside, _ := strings.Cut(it.RelPath, "/"+it.Artifact.ID+"/")
		return review.SkillFile(inside, raw)
	}
	return review.Markdown(raw)
}

// ReviewRestore says what putting a snapshot back lets run or allows that
// isn't so now.
func (e *Engine) ReviewRestore(snap *Snapshot) ([]review.Notice, error) {
	var out []review.Notice
	for _, en := range snap.Entries {
		saved := filepath.Join(snap.dir, "files", string(en.Agent), snapshotRel(en.Root, en.RelPath))
		then, err := filesAt(saved, en.IsDir, "")
		if err != nil {
			return nil, err
		}
		if en.sharedJSON() {
			content, _, err := snap.restored(en)
			if err != nil {
				return nil, err
			}
			then = map[string][]byte{"": content}
		}
		now, err := filesAt(en.AbsPath, en.IsDir, en.project())
		if err != nil {
			now = nil // unreadable now: show all of it
		}
		for _, n := range savedFacts(en, then).NotIn(savedFacts(en, now)).Without(review.Sets).Notices(en.RelPath, "file") {
			n.Agents = []string{string(en.Agent)}
			out = append(out, n)
		}
	}
	return out, nil
}

// filesAt reads a file (under the name "") or a whole folder.
func filesAt(abs string, isDir bool, project string) (map[string][]byte, error) {
	if info, err := os.Stat(abs); err == nil {
		isDir = info.IsDir()
	}
	if isDir {
		c, err := store.ReadTree(abs)
		return c.Files, err
	}
	raw, err := readFile(abs, project)
	return map[string][]byte{"": raw}, err
}

func savedFacts(en SnapshotEntry, files map[string][]byte) review.Facts {
	var out review.Facts
	for name, raw := range files {
		rel := path.Join(filepath.ToSlash(en.RelPath), name)
		switch base := path.Base(rel); {
		case strings.HasSuffix(base, ".json") && !strings.Contains(rel, "skills/"):
			out = append(out, review.JSON(raw)...)
		case base == "mcp.yaml":
			out = append(out, review.Artifact(domain.KindMCP, map[string][]byte{base: raw})...)
		case base == "hook.yaml":
			out = append(out, review.Artifact(domain.KindHook, map[string][]byte{base: raw})...)
		case strings.HasPrefix(rel, "settings/"):
			out = append(out, review.Artifact(domain.KindSettings, map[string][]byte{base: raw})...)
		case strings.HasPrefix(rel, "commands/"):
			out = append(out, review.Markdown(raw)...)
		default:
			if name == "" {
				name = base
			}
			out = append(out, review.SkillFile(name, raw)...)
		}
	}
	return out
}

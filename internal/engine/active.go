package engine

import (
	"context"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
)

// ActiveCopy is what loadout installed from an artifact that can't be used any
// more. The agent goes on using it until someone removes it.
type ActiveCopy struct {
	Agent domain.AgentID `json:"agent"`
	Path  string         `json:"path"`
	// Edited: you changed the copy.
	Edited bool `json:"edited,omitempty"`
	// Unsure is why loadout can't tell which part of the file came from it.
	Unsure string `json:"unsure,omitempty"`
}

// findActive names, for each artifact the plan leaves out, its copies in the
// agents f asks for: just what an uninstall would take out.
func (e *Engine) findActive(ctx context.Context, p *Plan, f Filter) error {
	for i, b := range p.Broken {
		if b.Place != "" {
			continue
		}
		all, err := e.PlanCopyRemoval(ctx, b.Artifact.ID, f.Agents)
		if err != nil {
			return err
		}
		untouched, err := e.PlanRemoval(ctx, []string{b.Artifact.ID}, RemovalOptions{Agents: f.Agents})
		if err != nil {
			return err
		}
		for _, it := range all.Items {
			p.Broken[i].Active = append(p.Broken[i].Active, ActiveCopy{
				Agent: it.Agent, Path: it.AbsPath,
				Edited: !slices.ContainsFunc(untouched.Items, it.sameTarget),
			})
		}
		for _, w := range all.Warnings {
			p.Broken[i].Active = append(p.Broken[i].Active, ActiveCopy{Agent: w.Agent, Path: w.RelPath, Unsure: w.Reason})
		}
	}
	return nil
}

// PlanCopyRemoval is the uninstall of an artifact that can't be used, with the
// edits in its copies. It keeps the store's files, and the records of what it
// can't take out.
func (e *Engine) PlanCopyRemoval(ctx context.Context, id string, agents []domain.AgentID) (*RemovalPlan, error) {
	rp, err := e.PlanRemoval(ctx, []string{id}, RemovalOptions{Force: true, Agents: agents})
	if err != nil {
		return nil, err
	}
	rp.Items = slices.DeleteFunc(rp.Items, func(it Item) bool { return !it.seen.exists })
	st, err := e.loadState()
	if err != nil {
		return nil, err
	}
	for _, w := range rp.Warnings {
		key := StateKey{Artifact: id, Agent: w.Agent}
		if rp.RetainState[key] == nil {
			rp.RetainState[key] = map[string]string{}
		}
		rp.RetainState[key][w.RelPath] = st.get(id, string(w.Agent), w.RelPath)
	}
	return rp, nil
}

// recordedTarget says from the install record alone how a file was written,
// for an artifact whose files in the store can't be read or have changed.
func (e *Engine) recordedTarget(art domain.Artifact, key, record string) (adapter.TargetFile, bool) {
	tf := adapter.TargetFile{RelPath: key, Mode: 0o644}
	for prefix, root := range map[string]adapter.TargetRoot{
		userHomeKey: adapter.RootUserHome, movedHomeKey: adapter.RootMovedHome, projectKey + e.ProjectRoot + "::": adapter.RootProject,
	} {
		if rel, ok := strings.CutPrefix(key, prefix); ok {
			tf.RelPath, tf.Root = rel, root
		}
	}
	keys, _ := recordedKeys(record, nil)
	switch {
	case strings.Contains(tf.RelPath, "::"): // another project's
		return tf, false
	case keys != nil:
		tf.Merge = adapter.MergeJSON
	case strings.HasSuffix(tf.RelPath, ".json") && art.Kind != domain.KindSkill:
		return tf, false // an old record that doesn't say which values
	case art.Kind == domain.KindInstruction:
		tf.Merge = adapter.MergeBlock
	default:
		tf.Merge = adapter.MergeReplace
	}
	return tf, true
}

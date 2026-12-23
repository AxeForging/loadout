package engine

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
)

// What runs something, loosens permissions or takes protection away needs a
// yes of its own. The
// yes is for exactly what would be written and is kept in the state file, so
// a cloned store or an imported bundle brings none along. Every write pass
// checks it here: an item without one is left out, whatever the caller asked.

// place is one artifact on one agent.
type place struct {
	artifact string
	agent    domain.AgentID
}

func (it Item) place() place { return place{it.Artifact.ID, it.Agent} }

// question is what one place needs a yes for and doesn't have one yet.
type question struct {
	sum   string // of the content the yes counts for
	again bool   // there was a yes for other content
	facts review.Facts
}

// Ask is an item that needs a yes of its own.
type Ask struct {
	Artifact domain.Artifact
	Agents   []domain.AgentID
	// Again: it had a yes, and changed since.
	Again bool
	// Review says what it runs or loosens, all of it.
	Review []review.Notice
}

// questionFor returns the question about one artifact's targets on one agent,
// or nil when nothing in it runs or loosens anything. It is about all the
// artifact brings, also where a part is held back.
func questionFor(items []Item, content domain.Content) *question {
	art := items[0].Artifact
	var facts review.Facts
	var parts []string
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.StateKey] {
			continue // another part of the same file
		}
		seen[it.StateKey] = true
		if it.rendered != nil {
			it.Fragment = it.rendered
		}
		facts = append(facts, targetFacts(it, it.Fragment).Asking()...)
		parts = append(parts, it.RelPath, string(it.Fragment))
	}
	if art.Kind == domain.KindHook {
		facts = facts.WithScript(hookScript(content.Files, items))
	}
	if len(facts) == 0 && art.Kind != domain.KindSettings {
		facts = review.Artifact(art.Kind, content.Files).Asking()
	}
	switch {
	case len(facts) == 0 && art.Kind != domain.KindHook && art.Kind != domain.KindMCP:
		return nil
	case art.Kind == domain.KindSettings:
		return &question{sum: facts.Sum(), facts: facts} // the others can change freely
	}
	raw, _ := json.Marshal(parts)
	return &question{sum: fmt.Sprintf("%x", sha256.Sum256(raw)), facts: facts}
}

// lostProtection is what writing the items takes away that protects now, such
// as a denied command. Once written it is gone, so the yes to it is for this
// one time and no part of the question's sum.
func lostProtection(items []Item) review.Facts {
	var out review.Facts
	for _, it := range items {
		if it.Merge != adapter.MergeJSON || it.Op == OpNoop || it.Artifact.Kind == domain.KindHook {
			continue // a hook always needs a yes, with all it does
		}
		then, err := it.merge(it.seen.data)
		if err != nil {
			continue // the write fails the same way
		}
		out = append(out, review.JSON(then).Lost(review.JSON(it.seen.data))...)
	}
	return out
}

// noteQuestion remembers what the plan has to ask about these items, unless
// this content got its yes before.
func (p *Plan) noteQuestion(items []Item, content domain.Content, st state) {
	if len(items) == 0 {
		return
	}
	p.contents[items[0].Artifact.ID] = content
	q, at, lost := questionFor(items, content), items[0].place(), lostProtection(items)
	if q == nil && len(lost) == 0 {
		return
	}
	if q == nil {
		q = &question{sum: review.Facts(nil).Sum()}
	}
	had := st.Yes[at.artifact][st.group(at.agent)]
	if had == q.sum && len(lost) == 0 {
		return
	}
	q.facts = append(q.facts, lost...)
	q.again = had != ""
	if p.questions == nil {
		p.questions = map[place]*question{}
	}
	p.questions[at] = q
}

// Waits reports whether the item is left out until its artifact gets a yes.
func (p *Plan) Waits(it Item) bool {
	return p.questions[it.place()] != nil && !p.allowed[it.Artifact.ID]
}

// Allow notes the person's yes to one artifact, as this plan shows it.
func (p *Plan) Allow(artifact string) {
	if p.allowed == nil {
		p.allowed = map[string]bool{}
	}
	p.allowed[artifact] = true
}

// Where names the agents an ask is about: a yes never goes further.
func (a Ask) Where() string {
	names := make([]string, len(a.Agents))
	for i, id := range a.Agents {
		names[i] = string(id)
	}
	return strings.Join(names, ", ")
}

// Asks lists what the plan would write and has no yes for.
func (p *Plan) Asks() []Ask {
	var out []Ask
	seen := map[place]bool{}
	at := map[string]int{}
	for _, it := range p.Changes() {
		if !p.Waits(it) || seen[it.place()] {
			continue
		}
		seen[it.place()] = true
		q := p.questions[it.place()]
		i, known := at[it.Artifact.ID]
		if !known {
			i = len(out)
			at[it.Artifact.ID] = i
			out = append(out, Ask{Artifact: it.Artifact})
		}
		a := &out[i]
		a.Agents = append(a.Agents, it.Agent)
		a.Again = a.Again || q.again
		a.Review = addNotices(a.Review, p.notices(q.facts, it.Artifact), it.Agent)
	}
	// A new version of a script counts for all that start it.
	for i, a := range out {
		out[i].Review = p.together(a.Review)
		for _, id := range p.alsoIn[a.Artifact.ID] {
			if slices.Contains(a.Agents, adapter.HookAgents[id].Reads) && !slices.Contains(a.Agents, id) {
				out[i].Agents = append(out[i].Agents, id)
			}
		}
	}
	return out
}

// together shows each script once. Its title also names an agent that starts it
// in another's folder and has nothing to write itself.
func (p *Plan) together(notices []review.Notice) []review.Notice {
	out := review.Together(notices)
	for _, n := range out {
		for i := range n.Files {
			f := &n.Files[i]
			agents := f.Agents
			if agents == nil {
				agents = n.Agents
			}
			for _, id := range p.alsoIn[n.Artifact] {
				if slices.Contains(agents, string(adapter.HookAgents[id].Reads)) && !slices.Contains(agents, string(id)) {
					agents = append(slices.Clone(agents), string(id))
					f.Agents = agents
				}
			}
		}
	}
	return out
}

// hookScript is the script of a hook, as its agents get it.
func hookScript(files map[string][]byte, items []Item) (string, []byte) {
	spec, err := domain.ParseHookSpec(files["hook.yaml"])
	if err != nil {
		return "", nil
	}
	for _, it := range items {
		if it.Merge == adapter.MergeReplace {
			return spec.Script, it.Fragment
		}
	}
	return spec.Script, files[spec.Script]
}

// notices words facts about an artifact, with where its files can be read.
func (p *Plan) notices(facts review.Facts, art domain.Artifact) []review.Notice {
	return review.At(facts.Notices(art.ID, string(art.Kind)), filepath.Join(p.storeRoot, filepath.FromSlash(art.Path)))
}

// addNotices adds one agent's notices; the same on several agents is one.
func addNotices(to, notices []review.Notice, agent domain.AgentID) []review.Notice {
next:
	for _, n := range notices {
		for i := range to {
			if to[i].Artifact == n.Artifact && to[i].Does == n.Does && to[i].What == n.What && review.SameFiles(to[i], n) {
				to[i].Agents = append(to[i].Agents, string(agent))
				continue next
			}
		}
		n.Agents = []string{string(agent)}
		to = append(to, n)
	}
	return to
}

// leaveOut marks everything that waits for a yes as held, so that nothing of
// it is written or recorded, and returns the changes that remain.
func (p *Plan) leaveOut() []Item {
	p.Waiting = p.Asks()
	waits := map[place]bool{}
	for _, a := range p.Waiting {
		for _, agent := range a.Agents {
			waits[place{a.Artifact.ID, agent}] = true
		}
	}
	for i := range p.Items {
		if waits[p.Items[i].place()] {
			p.Items[i].held = true
		}
	}
	var ready []Item
	for _, it := range p.Changes() {
		if !waits[it.place()] {
			ready = append(ready, it)
		}
	}
	return ready
}

// recordYes keeps the answers for what was written. A yes to something the
// plan didn't change was never shown, so it isn't kept.
func (p *Plan) recordYes(st *state) {
	for _, it := range p.Changes() {
		at := it.place()
		q := p.questions[at]
		if q == nil || !p.allowed[at.artifact] || it.held {
			continue
		}
		if st.Yes == nil {
			st.Yes = map[string]map[string]string{}
		}
		if st.Yes[at.artifact] == nil {
			st.Yes[at.artifact] = map[string]string{}
		}
		st.Yes[at.artifact][st.group(at.agent)] = q.sum
	}
}

// Asks lists what a switch would uninstall and has no yes for: what protects
// something, such as a guard or denied commands, that install doesn't bring
// again. Naming an artifact in 'loadout rm' is that yes.
func (rp *RemovalPlan) Asks(install *Plan) []Ask {
	var out []Ask
	for _, n := range rp.Review(install) {
		if rp.allowed[n.Artifact] {
			continue
		}
		i := slices.IndexFunc(out, func(a Ask) bool { return a.Artifact.ID == n.Artifact })
		if i < 0 {
			i = len(out)
			at := slices.IndexFunc(rp.Items, func(it Item) bool { return it.Artifact.ID == n.Artifact })
			out = append(out, Ask{Artifact: rp.Items[at].Artifact})
		}
		for _, agent := range n.Agents {
			if id := domain.AgentID(agent); !slices.Contains(out[i].Agents, id) {
				out[i].Agents = append(out[i].Agents, id)
			}
		}
		out[i].Review = append(out[i].Review, n)
	}
	return out
}

// Allow notes the person's yes to uninstalling one artifact.
func (rp *RemovalPlan) Allow(artifact string) {
	if rp.allowed == nil {
		rp.allowed = map[string]bool{}
	}
	rp.allowed[artifact] = true
}

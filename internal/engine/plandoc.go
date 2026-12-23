package engine

import (
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
)

// PlanDoc is a plan as JSON, the same for the web UI and 'sync --json'. It
// holds no secret: settings, reviews and choices have theirs masked, and what
// is in the files is left out.
type PlanDoc struct {
	Changes   []ChangeDoc     `json:"changes"`
	Conflicts []ChangeDoc     `json:"conflicts"`
	Broken    []BrokenDoc     `json:"broken"`
	Skipped   []SkipDoc       `json:"skipped"`
	Review    []review.Notice `json:"review"`
	Asks      []AskDoc        `json:"asks"`
	// Settings are the ones items in the store disagree about.
	Settings []Clash `json:"settings"`
	// NotFor says which agents don't get something, and why.
	NotFor []NotForDoc `json:"notFor"`
}

// ChangeDoc is one file a plan changes, or keeps back.
type ChangeDoc struct {
	Op       string `json:"op"`
	Agent    string `json:"agent"`
	Artifact string `json:"artifact"`
	RelPath  string `json:"relPath"`
	Reason   string `json:"reason,omitempty"`
	// ChangedKeys names the settings a merge would change (see Item).
	ChangedKeys []string `json:"changedKeys,omitempty"`
	// Settings are those keys with their old and new value, for a settings item.
	Settings []SettingChange `json:"settings,omitempty"`
	Notes    []string        `json:"notes,omitempty"`
}

// BrokenDoc is an artifact left out because its files in the store can't be used.
type BrokenDoc struct {
	Artifact string `json:"artifact"`
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	// Agent and File are set when that file of the agent is the problem.
	Agent string `json:"agent"`
	File  string `json:"file"`
	// Active are the copies agents still use.
	Active []ActiveCopy `json:"active"`
}

// SkipDoc is an agent a plan left out.
type SkipDoc struct {
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
}

// AskDoc is an item that needs a yes of its own.
type AskDoc struct {
	Artifact string           `json:"artifact"`
	Kind     string           `json:"kind"`
	Agents   []domain.AgentID `json:"agents"`
	// Again: it had a yes, and changed since.
	Again  bool            `json:"again"`
	Review []review.Notice `json:"review"`
	// OnlyIfReplaced: it is only written when files of the person are replaced.
	OnlyIfReplaced bool `json:"onlyIfReplaced,omitempty"`
}

// Doc describes the plan; its lists are never null.
func (p *Plan) Doc() PlanDoc {
	doc := PlanDoc{
		Changes: []ChangeDoc{}, Conflicts: []ChangeDoc{},
		Broken: p.BrokenDocs(), Skipped: p.SkipDocs(),
		Review: append([]review.Notice{}, p.Review()...), Asks: p.askDocs(), Settings: append([]Clash{}, p.Clashes...),
		NotFor: p.NotForDocs(),
	}
	for _, it := range p.Changes() {
		doc.Changes = append(doc.Changes, changeDoc(string(it.Op), it))
	}
	for _, it := range p.Conflicts() {
		op := "conflict"
		if it.LocalEdit {
			op = "overwrite-local"
		}
		doc.Conflicts = append(doc.Conflicts, changeDoc(op, it))
	}
	return doc
}

func changeDoc(op string, it Item) ChangeDoc {
	return ChangeDoc{Op: op, Agent: string(it.Agent), Artifact: it.Artifact.ID, RelPath: it.RelPath, ChangedKeys: it.ChangedKeys, Settings: it.Settings(), Notes: it.Notes}
}

// BrokenDocs names the artifacts the plan left out.
func (p *Plan) BrokenDocs() []BrokenDoc {
	out := []BrokenDoc{}
	for _, b := range p.Broken {
		out = append(out, BrokenDoc{Artifact: b.Artifact.ID, Kind: string(b.Artifact.Kind), Reason: b.Reason, Agent: string(b.Agent), File: b.Place, Active: append([]ActiveCopy{}, b.Active...)})
	}
	return out
}

// SkipDocs names the agents the plan left out.
func (p *Plan) SkipDocs() []SkipDoc {
	out := []SkipDoc{}
	for _, s := range p.Skips {
		out = append(out, SkipDoc{Agent: string(s.Agent), Reason: s.Reason})
	}
	slices.SortStableFunc(out, func(a, b SkipDoc) int { return strings.Compare(a.Agent, b.Agent) })
	return out
}

// AskDocs describes questions.
func AskDocs(asks []Ask) []AskDoc {
	out := []AskDoc{}
	for _, a := range asks {
		out = append(out, AskDoc{Artifact: a.Artifact.ID, Kind: string(a.Artifact.Kind), Agents: a.Agents, Again: a.Again, Review: append([]review.Notice{}, a.Review...)})
	}
	return out
}

// askDocs lists the plan's asks, also those that only come up when the
// person's own files are replaced.
func (p *Plan) askDocs() []AskDoc {
	out := AskDocs(p.Asks())
	forced := *p
	forced.OverwriteConflicts = true
	for _, a := range AskDocs(forced.Asks()) {
		if !slices.ContainsFunc(out, func(o AskDoc) bool { return o.Artifact == a.Artifact }) {
			a.OnlyIfReplaced = true
			out = append(out, a)
		}
	}
	return out
}

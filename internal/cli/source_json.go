package cli

import (
	"errors"
	"sort"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

// The --json documents below are a contract other tools (IDEs) read: field
// names are stable, every key is always present (lists are [] not null), and
// nothing else is printed on stdout while --json is set. Golden files in
// testdata/json pin each shape.

func jsonFlag() cli.Flag {
	return &cli.BoolFlag{Name: "json", Usage: "Print a stable JSON document on stdout (nothing else)"}
}

func dryRunFlag() cli.Flag {
	return &cli.BoolFlag{Name: "dry-run", Usage: "Print the plan and write nothing"}
}

func strs(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

// ---- check ----

type checkDoc struct {
	Sources []checkSourceDoc `json:"sources"`
}

type checkSourceDoc struct {
	Name      string `json:"name"`
	Pinned    string `json:"pinned"`
	Remote    string `json:"remote"`
	HasUpdate bool   `json:"hasUpdate"`
	Held      bool   `json:"held"`
	HeldAt    string `json:"heldAt"`
	NewerTag  string `json:"newerTag"`
	Error     string `json:"error"`
	// Items are the source's items in the store.
	Items []source.ItemStatus `json:"items"`
	// LeftOut is everything the source holds that is not in the store.
	LeftOut []source.LeftOut `json:"leftOut"`
}

func newCheckDoc(results []source.CheckResult) checkDoc {
	doc := checkDoc{Sources: []checkSourceDoc{}}
	for _, r := range results {
		s := checkSourceDoc{
			Name: r.Name, Pinned: r.Pinned, Remote: r.Remote, HasUpdate: r.HasUpdate,
			Held: r.Held, HeldAt: r.HeldAt, NewerTag: r.NewerTag,
			Items:   itemDocs(r.Items),
			LeftOut: leftOutDocs(r.LeftOut),
		}
		if err := errors.Join(r.Err, r.ItemsErr); err != nil {
			s.Error = err.Error()
		}
		doc.Sources = append(doc.Sources, s)
	}
	return doc
}

// filled is a list for a document: never null.
func filled[T any](in []T) []T { return append([]T{}, in...) }

func itemDocs(items []source.ItemStatus) []source.ItemStatus {
	out := filled(items)
	for i := range out {
		out[i].Settings, out[i].Needs = filled(out[i].Settings), filled(out[i].Needs)
	}
	return out
}

func leftOutDocs(items []source.LeftOut) []source.LeftOut {
	out := filled(items)
	for i := range out {
		out[i].Settings, out[i].Review, out[i].Needs = filled(out[i].Settings), filled(out[i].Review), filled(out[i].Needs)
	}
	return out
}

// ---- source add ----

type addDoc struct {
	Source    string                  `json:"source"`
	URL       string                  `json:"url"`
	Ref       string                  `json:"ref"`
	Subdir    string                  `json:"subdir"`
	Pinned    string                  `json:"pinned"`
	Added     []string                `json:"added"`
	Skipped   []string                `json:"skipped"`
	Items     []source.AddedItem      `json:"items"` // the added ones, with their kinds
	Ambiguous []source.AmbiguousSkill `json:"ambiguous"`
	LeftOut   []source.LeftOut        `json:"leftOut"`
	Review    []review.Notice         `json:"review"`
}

func newAddDoc(r source.AddResult) addDoc {
	return addDoc{
		Source: r.Ref.Name, URL: r.Ref.URL, Ref: r.Ref.Ref, Subdir: r.Ref.Subdir, Pinned: r.Ref.Commit,
		Added: strs(r.Added), Skipped: strs(r.Skipped), Items: filled(r.Items),
		Ambiguous: append([]source.AmbiguousSkill{}, r.Ambiguous...),
		LeftOut:   leftOutDocs(r.LeftOut),
		Review:    append([]review.Notice{}, r.Review...),
	}
}

// ---- source list ----

type listDoc struct {
	Sources []listSourceDoc `json:"sources"`
}

type listSourceDoc struct {
	Name     string         `json:"name"`
	URL      string         `json:"url"`
	Ref      string         `json:"ref"`
	Pinned   string         `json:"pinned"`
	Subdir   string         `json:"subdir"`
	Held     bool           `json:"held"`
	HeldAt   string         `json:"heldAt"`
	Previous string         `json:"previous"`
	Skills   map[string]int `json:"skills"`
}

func newListSourceDoc(r domain.SourceRef, states map[string]source.SkillState) listSourceDoc {
	skills := map[string]int{string(source.SkillOK): 0, string(source.SkillEdited): 0, string(source.SkillLegacy): 0}
	for _, st := range states {
		skills[string(st)]++
	}
	return listSourceDoc{
		Name: r.Name, URL: r.URL, Ref: r.Ref, Pinned: r.Commit, Subdir: r.Subdir,
		Held: r.Held, HeldAt: r.HeldAt, Previous: r.Previous, Skills: skills,
	}
}

// ---- source versions ----

type versionsDoc struct {
	Source  string       `json:"source"`
	Ref     string       `json:"ref"`
	Pinned  string       `json:"pinned"`
	Held    bool         `json:"held"`
	HeldAt  string       `json:"heldAt"`
	Tags    []versionDoc `json:"tags"`
	Commits []commitDoc  `json:"commits"`
}

type versionDoc struct {
	Name    string `json:"name"`
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
	Current bool   `json:"current"`
}

type commitDoc struct {
	Commit  string `json:"commit"`
	Date    string `json:"date"`
	Subject string `json:"subject"`
	Current bool   `json:"current"`
}

func newVersionsDoc(name string, v source.Versions) versionsDoc {
	doc := versionsDoc{
		Source: name, Ref: v.Ref, Pinned: v.Pinned, Held: v.Held, HeldAt: v.HeldAt,
		Tags: []versionDoc{}, Commits: []commitDoc{},
	}
	for _, t := range v.Tags {
		doc.Tags = append(doc.Tags, versionDoc{Name: t.Name, Commit: t.Commit, Date: t.Date, Subject: t.Subject, Current: t.Current})
	}
	for _, c := range v.Commits {
		doc.Commits = append(doc.Commits, commitDoc{Commit: c.Commit, Date: c.Date, Subject: c.Subject, Current: c.Current})
	}
	return doc
}

// ---- update / source pin plans (--dry-run) ----

type plansDoc struct {
	Plans []planDoc `json:"plans"`
	// Errors are the sources no plan could be made for.
	Errors []planErrorDoc `json:"errors"`
}

type planErrorDoc struct {
	Source string `json:"source"`
	Error  string `json:"error"`
}

// planDoc is one source's plan. held is whether the source is held once the
// plan is applied (a pin holds it; update skips a held source, with target
// null and nothing in the lists).
type planDoc struct {
	Source         string     `json:"source"`
	From           string     `json:"from"`
	To             string     `json:"to"`
	Target         *targetDoc `json:"target"`
	Held           bool       `json:"held"`
	UpToDate       bool       `json:"upToDate"`
	Back           int        `json:"back"`
	Log            []string   `json:"log"`
	Added          []string   `json:"added"`
	Changed        []string   `json:"changed"`
	LocallyEdited  []string   `json:"locallyEdited"`
	Conflicts      []string   `json:"conflicts"`
	Removed        []string   `json:"removed"`
	NotAtTarget    []string   `json:"notAtTarget"`
	OwnedElsewhere []string   `json:"ownedElsewhere"`
	LegacyBaseline []string   `json:"legacyBaseline"`
	// Ambiguous skills are in several folders of the source: never touched.
	Ambiguous []source.AmbiguousSkill `json:"ambiguous"`
	// Only names the items a plan is about when it isn't the whole source; to
	// is then where those come from, and the source's commit stays at from.
	Only     []string         `json:"only"`
	KeptBack []string         `json:"keptBack"`
	LeftOut  []source.LeftOut `json:"leftOut"`
	// Items are yours whose version in the source can't be used.
	Items []source.ItemStatus `json:"items"`
	Undo  bool                `json:"undo"`
	Diff  string              `json:"diff"` // what a plan about named items changes
}

type targetDoc struct {
	Revision string `json:"revision"`
	Kind     string `json:"kind"`
	Commit   string `json:"commit"`
}

// localIDs names planned skills by their store artifact (alias-aware), the
// name 'loadout status' and 'loadout diff' use.
func localIDs(sks []source.Found) []string {
	out := []string{}
	for _, sk := range sks {
		if sk.LocalID != "" {
			out = append(out, sk.LocalID)
		} else {
			out = append(out, sk.Name)
		}
	}
	return out
}

func newPlanDoc(p *source.UpdatePlan) planDoc {
	doc := planDoc{
		Source: p.Ref.Name, From: p.Ref.Commit, To: p.NewCommit,
		Held: p.LockEntry().Held, UpToDate: p.UpToDate, Back: p.Back, Log: strs(p.Log),
		Added: localIDs(p.Added), Changed: localIDs(p.Changed),
		LocallyEdited: localIDs(p.LocallyEdited), Conflicts: localIDs(p.Conflicts),
		Removed: strs(p.RemovedIDs), NotAtTarget: strs(p.NotAtTarget), OwnedElsewhere: strs(p.OwnedElsewhere), LegacyBaseline: strs(p.LegacyBaseline),
		Ambiguous: append([]source.AmbiguousSkill{}, p.Ambiguous...),
		Only:      strs(p.Only), KeptBack: localIDs(p.KeptBack), LeftOut: leftOutDocs(p.LeftOut), Items: p.Unusable(),
		Undo: p.Undo, Diff: p.Diff,
	}
	if p.Target != nil {
		doc.Target = &targetDoc{Revision: p.Target.Revision, Kind: p.Target.Kind, Commit: p.Target.Commit}
	}
	return doc
}

// ---- status ----

type statusDoc struct {
	Artifacts []statusRowDoc `json:"artifacts"`
	Skipped   []skipDoc      `json:"skipped"`
	Broken    []brokenDoc    `json:"broken"`
	// Settings are the ones items in the store disagree about.
	Settings []engine.Clash `json:"settings"`
}

// brokenDoc is an artifact left out because its files in the store can't be used.
type brokenDoc struct {
	Artifact string `json:"artifact"`
	Kind     string `json:"kind"`
	Reason   string `json:"reason"`
	// Agent and File are set when that file of the agent is the problem.
	Agent string `json:"agent"`
	File  string `json:"file"`
	// Active are the copies agents still use.
	Active []engine.ActiveCopy `json:"active"`
}

type statusRowDoc struct {
	Artifact string `json:"artifact"`
	Kind     string `json:"kind"`
	Agent    string `json:"agent"`
	State    string `json:"state"`
}

type skipDoc struct {
	Agent  string `json:"agent"`
	Reason string `json:"reason"`
}

func newStatusDoc(rows []engine.StatusRow, plan *engine.Plan) statusDoc {
	doc := statusDoc{Artifacts: []statusRowDoc{}, Skipped: []skipDoc{}, Broken: []brokenDoc{}, Settings: []engine.Clash{}}
	for _, r := range rows {
		doc.Artifacts = append(doc.Artifacts, statusRowDoc{Artifact: r.Artifact, Kind: string(r.Kind), Agent: string(r.Agent), State: string(r.State)})
	}
	if plan != nil {
		doc.Settings = append(doc.Settings, plan.Clashes...)
		for _, b := range plan.Broken {
			doc.Broken = append(doc.Broken, brokenDoc{Artifact: b.Artifact.ID, Kind: string(b.Artifact.Kind), Reason: b.Reason, Agent: string(b.Agent), File: b.Place, Active: append([]engine.ActiveCopy{}, b.Active...)})
		}
		for _, s := range plan.Skips {
			doc.Skipped = append(doc.Skipped, skipDoc{Agent: string(s.Agent), Reason: s.Reason})
		}
	}
	sort.SliceStable(doc.Skipped, func(i, j int) bool { return doc.Skipped[i].Agent < doc.Skipped[j].Agent })
	return doc
}

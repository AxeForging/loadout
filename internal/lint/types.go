// Package lint checks skills (and commands' frontmatter) before they reach an
// agent: a table of rules with stable IDs over a parsed artifact, plus rules
// that compare artifacts with each other. It reads only; the one write path,
// ApplyFixes, sits behind a confirmation callback. Imports domain and store
// only.
package lint

import (
	"path"

	"github.com/AxeForging/loadout/internal/domain"
)

// Severity is how much a finding matters: errors fail `loadout lint`.
type Severity string

const (
	Error Severity = "error"
	Warn  Severity = "warn"
)

// Finding is one rule violation. Its JSON shape is a contract (R3): other
// tools read it, so fields are only ever added, never renamed.
type Finding struct {
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
	File     string   `json:"file"`
	Line     int      `json:"line"`
	Fixable  bool     `json:"fixable"`
	// Upstream marks a finding on a source-owned artifact: reported, never
	// fixed, and not counted unless asked. The artifact's origin carries it
	// in JSON.
	Upstream bool `json:"-"`
}

// Target is one artifact to lint: its identity plus its file set.
type Target struct {
	ID     string
	Kind   domain.ArtifactKind
	Origin string
	// Expected is the name the frontmatter must carry: the artifact ID, or
	// an aliased source skill's upstream name.
	Expected string
	// Upstream is true for source-owned artifacts (origin source:*).
	Upstream bool
	// Root is the directory Path is relative to (the store, or --path's dir).
	Root string
	// Path is the artifact's location under Root (a dir for skills, a file
	// for commands), slash-separated.
	Path  string
	Files map[string][]byte
	// Problem is why the files could not be read; Files is empty then.
	Problem string
}

// MainFile is the key in Files holding the frontmatter document.
func (t Target) MainFile() string {
	if t.Kind == domain.KindSkill {
		return "SKILL.md"
	}
	return path.Base(t.Path)
}

// MainRel is the main file's path relative to Root.
func (t Target) MainRel() string {
	if t.Kind == domain.KindSkill {
		return path.Join(t.Path, "SKILL.md")
	}
	return t.Path
}

// ArtifactReport is one artifact's findings.
type ArtifactReport struct {
	ID       string              `json:"id"`
	Kind     domain.ArtifactKind `json:"kind"`
	Origin   string              `json:"origin"`
	Findings []Finding           `json:"findings"`
}

// Report is the whole run; Errors and Warnings count only findings that
// count toward the exit code (see Tally).
type Report struct {
	Artifacts []ArtifactReport `json:"artifacts"`
	Errors    int              `json:"errors"`
	Warnings  int              `json:"warnings"`
}

// Tally recounts Errors and Warnings. Upstream findings count only when
// includeUpstream is set (R5).
func (r *Report) Tally(includeUpstream bool) {
	r.Errors, r.Warnings = 0, 0
	for _, a := range r.Artifacts {
		for _, f := range a.Findings {
			if f.Upstream && !includeUpstream {
				continue
			}
			if f.Severity == Error {
				r.Errors++
			} else {
				r.Warnings++
			}
		}
	}
}

// Only keeps the named artifacts, in report order.
func (r *Report) Only(ids []string) {
	if len(ids) == 0 {
		return
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	kept := r.Artifacts[:0]
	for _, a := range r.Artifacts {
		if want[a.ID] {
			kept = append(kept, a)
		}
	}
	r.Artifacts = kept
}

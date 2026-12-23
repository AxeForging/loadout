package lint

import (
	"fmt"

	"github.com/AxeForging/loadout/internal/domain"
)

// Run lints every target. Cross-artifact rules see the whole set, so lint
// the whole store and narrow the report with Only.
func Run(targets []Target, cfg Config) Report {
	ps := make([]*parsed, len(targets))
	sibs := newSiblings(targets)
	for i := range targets {
		p := parse(&targets[i])
		p.sibs = sibs
		for _, r := range rules {
			if (r.Commands || p.t.Kind == domain.KindSkill) && cfg.Enabled(r.ID) {
				r.check(p, cfg, r.Severity)
			}
		}
		ps[i] = p
	}
	crossCheck(ps, cfg)

	rep := Report{Artifacts: []ArtifactReport{}}
	for _, p := range ps {
		fs := cfg.apply(p.findings)
		for i := range fs {
			if p.t.Upstream {
				fs[i].Upstream, fs[i].Fixable = true, false
			}
		}
		if fs == nil {
			fs = []Finding{}
		}
		rep.Artifacts = append(rep.Artifacts, ArtifactReport{ID: p.t.ID, Kind: p.t.Kind, Origin: p.t.Origin, Findings: fs})
	}
	rep.Tally(false)
	return rep
}

// describe is a one-line summary of a finding for errors (e.g. a rejected
// AI draft).
func (f Finding) describe() string {
	if f.Line > 0 {
		return fmt.Sprintf("%s (%s:%d): %s", f.Rule, f.File, f.Line, f.Message)
	}
	return fmt.Sprintf("%s: %s", f.Rule, f.Message)
}

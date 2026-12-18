package lint

import (
	"regexp"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
)

// nearDuplicateShare is the word-set overlap (shared / all distinct words)
// at which two bodies count as near duplicates.
const nearDuplicateShare = 0.8

// minCompareWords keeps tiny bodies out of near-duplicate: two short
// skeletons share most of their words without being the same skill.
const minCompareWords = 20

var wordRe = regexp.MustCompile(`[a-z0-9]+`)

// crossCheck runs the rules that compare skills with each other. Skills
// still on the scaffold's TODO description are left out: they are not real
// skills yet, and description-todo already flags them.
func crossCheck(ps []*parsed, cfg Config) {
	var skills []*parsed
	for _, p := range ps {
		if p.t.Kind == domain.KindSkill && !p.isTODO() {
			skills = append(skills, p)
		}
	}
	copies := exactCopies(skills)
	if cfg.Enabled("duplicate-description") {
		for _, p := range skills {
			if c := copies[p]; len(c) > 0 {
				p.add("duplicate-description", Warn, 0, "identical to %s (same SKILL.md): an agent can't tell them apart, keep one", ids(c))
			}
		}
		duplicateDescriptions(skills, copies)
	}
	if cfg.Enabled("near-duplicate") {
		nearDuplicates(skills, copies)
	}
}

// exactCopies maps each skill to the others whose SKILL.md is the same.
// A copy is reported once, as such, not again by the rules below.
func exactCopies(skills []*parsed) map[*parsed][]*parsed {
	byText := map[string][]*parsed{}
	for _, p := range skills {
		if strings.TrimSpace(p.raw) != "" {
			byText[p.raw] = append(byText[p.raw], p)
		}
	}
	out := map[*parsed][]*parsed{}
	for _, g := range byText {
		for _, p := range g {
			for _, q := range g {
				if q != p {
					out[p] = append(out[p], q)
				}
			}
		}
	}
	return out
}

func isCopy(copies map[*parsed][]*parsed, p, q *parsed) bool {
	for _, c := range copies[p] {
		if c == q {
			return true
		}
	}
	return false
}

func duplicateDescriptions(skills []*parsed, copies map[*parsed][]*parsed) {
	groups := map[string][]*parsed{}
	for _, p := range skills {
		if d, ok := p.descText(); ok {
			key := strings.Join(strings.Fields(strings.ToLower(d)), " ")
			groups[key] = append(groups[key], p)
		}
	}
	for _, g := range groups {
		if len(g) < 2 {
			continue
		}
		for _, p := range g {
			var rest []*parsed
			for _, q := range g {
				if q != p && !isCopy(copies, p, q) {
					rest = append(rest, q)
				}
			}
			if len(rest) > 0 {
				p.add("duplicate-description", Warn, p.descLine, "same description as %s: an agent can't tell them apart", ids(rest))
			}
		}
	}
}

func nearDuplicates(skills []*parsed, copies map[*parsed][]*parsed) {
	sets := make([]map[string]bool, len(skills))
	for i, p := range skills {
		sets[i] = map[string]bool{}
		for _, w := range wordRe.FindAllString(strings.ToLower(p.body), -1) {
			sets[i][w] = true
		}
	}
	for i := range skills {
		for j := i + 1; j < len(skills); j++ {
			if len(sets[i]) < minCompareWords || len(sets[j]) < minCompareWords || isCopy(copies, skills[i], skills[j]) {
				continue
			}
			share := overlap(sets[i], sets[j])
			if share < nearDuplicateShare {
				continue
			}
			pct := int(share * 100)
			skills[i].add("near-duplicate", Warn, 0, "body shares %d%% of its words with %s (a heuristic): merge them or tell them apart", pct, skills[j].t.ID)
			skills[j].add("near-duplicate", Warn, 0, "body shares %d%% of its words with %s (a heuristic): merge them or tell them apart", pct, skills[i].t.ID)
		}
	}
}

// overlap is |a ∩ b| / |a ∪ b|.
func overlap(a, b map[string]bool) float64 {
	shared := 0
	for w := range a {
		if b[w] {
			shared++
		}
	}
	return float64(shared) / float64(len(a)+len(b)-shared)
}

// ids lists skills by ID, sorted.
func ids(ps []*parsed) string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.t.ID)
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}

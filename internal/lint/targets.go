package lint

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// Linted reports whether lint has rules for an artifact kind.
func Linted(k domain.ArtifactKind) bool {
	return k == domain.KindSkill || k == domain.KindCommand
}

// FromStore builds a target for every skill and command in the store.
func FromStore(s *store.Store) ([]Target, error) {
	var out []Target
	for _, a := range s.Manifest.Artifacts {
		if !Linted(a.Kind) {
			continue
		}
		c, err := s.Content(a)
		problem := ""
		if err != nil {
			problem = err.Error() // named as a finding; the others are still checked
		}
		out = append(out, Target{
			Problem: problem,
			ID:      a.ID, Kind: a.Kind, Origin: a.Origin,
			Expected: a.UpstreamName(),
			Upstream: strings.HasPrefix(a.Origin, "source:"),
			Root:     s.Root, Path: a.Path, Files: c.Files,
		})
	}
	return out, nil
}

// CheckStore lints a whole store with its own `lint:` settings.
func CheckStore(s *store.Store) (Report, []Target, error) {
	cfg, err := NewConfig(s.Manifest.Lint)
	if err != nil {
		return Report{}, nil, err
	}
	targets, err := FromStore(s)
	if err != nil {
		return Report{}, nil, err
	}
	return Run(targets, cfg), targets, nil
}

// FromDir finds skills in a plain folder that is not a store (a source
// repo's skills/, a CI checkout): dir itself when it holds SKILL.md, else
// every folder under it that does. A skill folder is not searched further;
// hidden folders and node_modules are skipped.
func FromDir(dir string) ([]Target, error) {
	root, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(root); err != nil {
		return nil, err
	} else if !info.IsDir() {
		return nil, fmt.Errorf("%s is not a folder", dir)
	}
	reader := &store.Store{Root: root}
	var out []Target
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		if p != root && (strings.HasPrefix(d.Name(), ".") || d.Name() == "node_modules") {
			return filepath.SkipDir
		}
		if info, err := os.Stat(filepath.Join(p, "SKILL.md")); err != nil || !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		id := filepath.Base(p)
		a := domain.Artifact{ID: id, Kind: domain.KindSkill, Path: filepath.ToSlash(rel)}
		c, err := reader.Content(a)
		if err != nil {
			return err
		}
		out = append(out, Target{
			ID: id, Kind: domain.KindSkill, Origin: "path", Expected: id,
			Root: root, Path: a.Path, Files: c.Files,
		})
		return filepath.SkipDir
	})
	if err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no SKILL.md found in %s or the folders under it", dir)
	}
	pathIDsOnCollision(out)
	return out, nil
}

// pathIDsOnCollision names skills that share a folder name (one copy per
// sync bucket, say) by their path from the root, so a finding can tell the
// copies apart. Expected stays the folder name.
func pathIDsOnCollision(ts []Target) {
	seen := map[string]int{}
	for _, t := range ts {
		seen[t.ID]++
	}
	for i := range ts {
		if seen[ts[i].ID] > 1 {
			ts[i].ID = ts[i].Path
		}
	}
}

// Unloadable says why an agent can't load a skill with this SKILL.md: no
// header, one that can't be read, or no name or description in it. "" when it
// can. Everything else lint finds doesn't stop one.
func Unloadable(skillMD []byte) string {
	p := parse(&Target{Kind: domain.KindSkill, Files: map[string][]byte{"SKILL.md": skillMD}})
	checkFrontmatter(p, Config{}, Error)
	checkFrontInvalid(p, Config{}, Error)
	if len(p.findings) == 0 && (!p.hasName || strings.TrimSpace(p.name) == "") {
		p.add("name-format", Error, 1, "frontmatter has no name")
	}
	checkDescMissing(p, Config{}, Error)
	if len(p.findings) == 0 {
		return ""
	}
	return p.findings[0].Message
}

// ValidateDraft lints a single SKILL.md (an AI draft about to become skill
// name) with the default rules; any error finding rejects it.
func ValidateDraft(name string, skillMD []byte) error {
	t := Target{
		ID: name, Kind: domain.KindSkill, Origin: "draft", Expected: name,
		Path: name, Files: map[string][]byte{"SKILL.md": skillMD},
	}
	rep := Run([]Target{t}, DefaultConfig())
	var problems []string
	for _, f := range rep.Artifacts[0].Findings {
		if f.Severity == Error {
			problems = append(problems, f.describe())
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("SKILL.md fails lint: %s", strings.Join(problems, "; "))
	}
	return nil
}

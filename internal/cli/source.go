package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/AxeForging/loadout/internal/config"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

func newSourceManager(cmd *cli.Command) (*source.Manager, error) {
	s, err := openStore(cmd)
	if err != nil {
		return nil, err
	}
	data, err := config.DataDir()
	if err != nil {
		return nil, err
	}
	return &source.Manager{Store: s, CacheDir: filepath.Join(data, "sources")}, nil
}

// pathExists reports whether p names something on disk (an existing local
// path is never read as owner/repo shorthand).
func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// parseAliases turns repeated --alias upstream=local flags into a map.
func parseAliases(raw []string) (map[string]string, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	for _, pair := range raw {
		upstream, local, ok := strings.Cut(pair, "=")
		if !ok || upstream == "" || local == "" {
			return nil, fmt.Errorf("invalid --alias %q: use <upstream-skill>=<local-name>", pair)
		}
		out[upstream] = local
	}
	return out, nil
}

// summarizeStates renders a source's offline skill states for the list
// column: "3 ok" / "2 ok, 1 edited" / "1 edited, 2 legacy" / "-" when the
// source owns nothing.
func summarizeStates(states map[string]source.SkillState) string {
	counts := map[source.SkillState]int{}
	for _, st := range states {
		counts[st]++
	}
	var parts []string
	for _, st := range []source.SkillState{source.SkillOK, source.SkillEdited, source.SkillLegacy} {
		if counts[st] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", counts[st], st))
		}
	}
	if len(parts) == 0 {
		return "-"
	}
	return strings.Join(parts, ", ")
}

func sourceCmd() *cli.Command {
	return &cli.Command{
		Name:  "source",
		Usage: "Track skills from external git repositories",
		Commands: []*cli.Command{
			{
				Name:      "add",
				Usage:     "Register a repository, import its skills, pin the commit",
				ArgsUsage: "<url | owner/repo | GitHub/GitLab tree or blob link>",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "name", Usage: "Source name (default: repository basename)"},
					&cli.StringFlag{Name: "ref", Usage: "Branch or tag (default: remote default branch)"},
					&cli.StringFlag{Name: "subdir", Usage: "Only discover skills under this subdirectory"},
					&cli.StringSliceFlag{Name: "alias", Usage: "Import a skill under a different local name: --alias <upstream>=<local> (repeatable); updates keep tracking the real upstream skill"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					raw := cmd.Args().First()
					if raw == "" {
						return fmt.Errorf("usage: loadout source add <url | owner/repo | page link>")
					}
					// owner/repo and GitHub/GitLab page links become a plain
					// URL (+ ref, subdir) first; validation then judges it.
					exp, err := source.ExpandAdd(raw, cmd.String("ref"), cmd.String("subdir"), pathExists)
					if err != nil {
						return err
					}
					url := exp.URL
					// A local repository is pinned by absolute path: a relative
					// one would mean something else from every other directory.
					if !exp.Expanded && !filepath.IsAbs(url) && (pathExists(url) || url == "." || url == ".." || strings.HasPrefix(url, "./") || strings.HasPrefix(url, "../")) {
						abs, err := filepath.Abs(url)
						if err != nil {
							return err
						}
						url = abs
					}
					if exp.Expanded {
						say("%s\n", exp.Describe())
					}
					name := cmd.String("name")
					if name == "" {
						name = strings.TrimSuffix(filepath.Base(url), ".git")
					}
					aliases, err := parseAliases(cmd.StringSlice("alias"))
					if err != nil {
						return err
					}
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					res, err := store.Changed(m.Store, func() (source.AddResult, error) {
						res, err := m.Add(ctx, name, url, exp.Ref, exp.Subdir, aliases)
						return res, source.ExplainLinkRef(err, exp)
					})
					if err != nil {
						return err
					}
					say("Added source %q pinned at %.10s\n", name, res.Ref.Commit)
					for _, id := range res.Added {
						say("  + skill %s\n", id)
					}
					for _, id := range res.Skipped {
						say("  ~ skipped %s (an artifact with this name already exists — import it under another name with 'loadout source import %s %s --as <local-name>')\n", id, name, id)
					}
					for _, a := range res.Ambiguous {
						say("  ~ skipped %s (%d folders have this name: %s — add the source with --subdir to pick one)\n", a.Name, len(a.Paths), strings.Join(a.Paths, ", "))
					}
					printLeftOut(res.LeftOut)
					printReview(res.Review, true)
					say("Run 'loadout sync' to install the imported skills.\n")
					return nil
				},
			},
			{
				Name:      "import",
				Usage:     "Import one skill from a registered source under a local alias (keeps tracking the real upstream skill)",
				ArgsUsage: "<source> <upstream-skill>",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "as", Usage: "Local artifact name (default: the upstream name)"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					src, upstream := cmd.Args().Get(0), cmd.Args().Get(1)
					if src == "" || upstream == "" {
						return fmt.Errorf("usage: loadout source import <source> <upstream-skill> [--as <local-name>]")
					}
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					art, err := store.Changed(m.Store, func() (domain.Artifact, error) {
						return m.ImportSkill(ctx, src, upstream, cmd.String("as"))
					})
					if err != nil {
						return err
					}
					if art.SourceName != "" {
						say("Imported %s as %q — updates keep tracking upstream %q.\n", upstream, art.ID, art.SourceName)
					} else {
						say("Imported %s from source %q.\n", art.ID, src)
					}
					notices, err := m.Review(art.ID)
					if err != nil {
						return err
					}
					printReview(notices, true)
					say("Run 'loadout sync' to install it.\n")
					return nil
				},
			},
			{
				Name:  "list",
				Usage: "List registered sources and their pins",
				Flags: []cli.Flag{jsonFlag()},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					refs, err := m.Lock()
					if err != nil {
						return err
					}
					if cmd.Bool("json") {
						return printSourceListJSON(m, refs)
					}
					if len(refs) == 0 {
						say("No sources registered. Add one with 'loadout source add <url>'.\n")
						return nil
					}
					w := table()
					sayTo(w, "NAME\tURL\tREF\tPINNED\tSUBDIR\tSTATE\n")
					for _, r := range refs {
						ref := r.Ref
						if ref == "" {
							ref = "(default)"
						}
						states, err := m.SkillStates(r.Name)
						if err != nil {
							return err
						}
						pinned := fmt.Sprintf("%.10s", r.Commit)
						if r.Held {
							pinned += " (held at " + r.HeldAt + ")"
						}
						sayTo(w, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, r.URL, ref, pinned, r.Subdir, summarizeStates(states))
					}
					return w.Flush()
				},
			},
			sourceVersionsCmd(),
			sourcePinCmd(),
			sourceUnpinCmd(),
			{
				Name:      "remove",
				Usage:     "Unregister a source (artifacts stay unless --purge)",
				ArgsUsage: "<name>",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "purge", Usage: "Also remove artifacts imported from this source"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					name := cmd.Args().First()
					if name == "" {
						return fmt.Errorf("usage: loadout source remove <name>")
					}
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					var removed []string
					if err := m.Store.Change(func() error {
						var rmErr error
						removed, rmErr = m.Remove(name, cmd.Bool("purge"))
						return rmErr
					}); err != nil {
						return err
					}
					say("Removed source %q\n", name)
					for _, id := range removed {
						say("  - purged skill %s (already-installed copies in agent homes are untouched)\n", id)
					}
					if !cmd.Bool("purge") {
						say("Imported artifacts were kept. Re-run with --purge to remove them from the store.\n")
					}
					return nil
				},
			},
		},
	}
}

func printSourceListJSON(m *source.Manager, refs []domain.SourceRef) error {
	doc := listDoc{Sources: []listSourceDoc{}}
	for _, r := range refs {
		states, err := m.SkillStates(r.Name)
		if err != nil {
			return err
		}
		doc.Sources = append(doc.Sources, newListSourceDoc(r, states))
	}
	return writeJSON(doc)
}

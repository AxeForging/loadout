package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/config"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/safetext"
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
	return &source.Manager{Store: s, CacheDir: filepath.Join(data, "sources"), NewsDir: filepath.Join(data, "source-news")}, nil
}

// pathExists reports whether p names something on disk (an existing local
// path is never read as owner/repo shorthand).
func pathExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// repoAddress is the plain address of what a person typed for a repository.
func repoAddress(raw, ref, subdir string) (source.Expansion, error) {
	exp, err := source.ExpandAdd(raw, ref, subdir, pathExists)
	if err != nil {
		return exp, err
	}
	// A local repository is kept by absolute path: a relative one would mean
	// something else from every other directory.
	if url := exp.URL; !exp.Expanded && !filepath.IsAbs(url) && (pathExists(url) || url == "." || url == ".." || strings.HasPrefix(url, "./") || strings.HasPrefix(url, "../")) {
		exp.URL, err = filepath.Abs(url)
	}
	return exp, err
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
		Usage: "Follow git repositories: skills, commands, instructions, settings, hooks and MCP servers",
		Commands: []*cli.Command{
			{
				Name:      "add",
				Usage:     "Follow a repository: take its skills, and the commands and instructions its loadout.yaml lists",
				ArgsUsage: "<url | owner/repo | GitHub/GitLab tree or blob link>",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "name", Usage: "Source name (default: repository basename)"},
					&cli.StringFlag{Name: "ref", Usage: "Branch or tag (default: remote default branch)"},
					&cli.StringFlag{Name: "subdir", Usage: "Only look under this subdirectory"},
					&cli.StringSliceFlag{Name: "alias", Usage: "Take an item under a different local name: --alias <upstream>=<local> (repeatable); updates keep tracking the real one"},
					&cli.StringSliceFlag{Name: "only", Usage: "Take only this item (repeatable; <kind>/<name> when two share a name); later ones are offered, never taken by themselves"},
					&cli.BoolFlag{Name: "none", Usage: "Follow the repo without taking anything yet; choose with 'loadout source import'"},
					jsonFlag(),
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					raw := cmd.Args().First()
					if raw == "" {
						return fmt.Errorf("usage: loadout source add <url | owner/repo | page link>")
					}
					// owner/repo and GitHub/GitLab page links become a plain
					// URL (+ ref, subdir) first; validation then judges it.
					exp, err := repoAddress(raw, cmd.String("ref"), cmd.String("subdir"))
					if err != nil {
						return err
					}
					url := exp.URL
					if exp.Expanded && !cmd.Bool("json") {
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
					only := cmd.StringSlice("only")
					if cmd.Bool("none") {
						if len(only) > 0 || len(aliases) > 0 {
							return fmt.Errorf("--none takes nothing, so it can't go with --only or --alias")
						}
						only = []string{}
					} else if len(only) == 0 {
						only = nil
					}
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					res, err := store.Changed(m.Store, func() (source.AddResult, error) {
						res, err := m.AddChosen(ctx, name, url, exp.Ref, exp.Subdir, aliases, only)
						return res, source.ExplainLinkRef(err, exp)
					})
					if err != nil {
						return err
					}
					if cmd.Bool("json") {
						return writeJSON(newAddDoc(res))
					}
					say("Added source %q pinned at %.10s\n", name, res.Ref.Commit)
					for _, it := range res.Items {
						say("  + %s %s\n", source.KindWord(it.Kind), it.ID)
					}
					for _, id := range res.Skipped {
						say("  ~ skipped %s (an artifact with this name already exists). Import it under another name:\n        loadout source import %s %s --as <name>\n", id, safetext.Word(name), safetext.Word(id))
					}
					for _, a := range res.Ambiguous {
						say("  ~ skipped %s (%d folders have this name: %s — add the source with --subdir to pick one)\n", a.Name, len(a.Paths), strings.Join(a.Paths, ", "))
					}
					for _, it := range res.Items {
						if err := printInstruction(m.Store, it.ID); err != nil {
							return err
						}
						printNeeds(it.ID, it.Needs)
					}
					printLeftOut(name, res.LeftOut, source.LeftOutNotTaken, source.LeftOutBadName, source.LeftOutBroken)
					printReview(res.Review, true)
					if only != nil {
						say("New ones are offered by 'loadout check', never taken by themselves. Take one later with:\n        loadout source import %s <item>\n", safetext.Word(name))
					}
					if len(res.Added) > 0 {
						say("Run 'loadout sync' to install what you took.\n")
					}
					return nil
				},
			},
			{
				Name:      "import",
				Usage:     "Take one item from a repo you follow, under a name of your own if you like; for settings, choose which",
				ArgsUsage: "<source> <item>",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "as", Usage: "Local name (default: its name in the repo)"},
					&cli.StringSliceFlag{Name: "settings", Usage: "Of a settings item: take only these, by name (permissions takes all below it; 'all' takes all); again to change your choice"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					src, upstream := cmd.Args().Get(0), cmd.Args().Get(1)
					if src == "" || upstream == "" {
						return fmt.Errorf("usage: loadout source import <source> <item> [--as <local-name>] [--settings <names>]")
					}
					m, err := newSourceManager(cmd)
					if err != nil {
						return err
					}
					art, err := store.Changed(m.Store, func() (domain.Artifact, error) {
						return m.Import(ctx, src, upstream, cmd.String("as"), cmd.StringSlice("settings")...)
					})
					if err != nil {
						return err
					}
					if art.SourceName != "" {
						say("Imported %s as %q — updates keep tracking upstream %q.\n", upstream, art.ID, art.SourceName)
					} else {
						say("Imported %s from source %q.\n", art.ID, src)
					}
					if art.Kind == domain.KindSettings {
						if err := printTaken(m.Store, art); err != nil {
							return err
						}
					}
					if err := printInstruction(m.Store, art.ID); err != nil {
						return err
					}
					notices, err := m.Review(art.ID)
					if err != nil {
						return err
					}
					printReview(notices, true)
					needs, err := m.Needs(art.ID)
					if err != nil {
						return err
					}
					printNeeds(art.ID, needs)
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
			checkCmd(),
			sourceVersionsCmd(),
			sourcePinCmd(),
			sourceUnpinCmd(),
			sourceUndoCmd(),
			sourceKeepBackCmd(),
			{
				Name:      "remove",
				Usage:     "Unregister a source (artifacts stay unless --purge)",
				ArgsUsage: "<name>",
				Flags: []cli.Flag{
					&cli.BoolFlag{Name: "purge", Usage: "Also remove artifacts imported from this source; a copy is saved first, and it asks when you edited one"},
					&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "With --purge: don't ask about items you edited"},
				},
				Action: withSource("loadout source remove <name>", 1, func(ctx context.Context, cmd *cli.Command, m *source.Manager, name string) error {
					removed, err := removeSource(cmd, m, name)
					if errors.Is(err, engine.ErrNotConfirmed) {
						say("Aborted — nothing removed.\n")
						return nil
					}
					if err != nil {
						return err
					}
					say("Removed source %q\n", name)
					for _, id := range removed {
						say("  - purged %s (already-installed copies in agent homes are untouched)\n", id)
					}
					if len(removed) > 0 {
						say("A copy of them was saved: 'loadout restore' lists it and brings them back.\n")
					}
					if !cmd.Bool("purge") {
						say("Imported artifacts were kept. Re-run with --purge to remove them from the store.\n")
					}
					return nil
				}),
			},
		},
	}
}

// removeSource drops a source and, with --purge, what came from it: after a
// yes when some of that is the person's own work, and a copy saved first.
func removeSource(cmd *cli.Command, m *source.Manager, name string) ([]string, error) {
	purge := cmd.Bool("purge")
	return store.Changed(m.Store, func() ([]string, error) {
		if purge {
			paths, edited, err := m.Purges(name)
			if err != nil {
				return nil, err
			}
			for _, id := range edited {
				say("  ! %s: you edited it, and your edits go with it\n", id)
			}
			if len(edited) > 0 && !cmd.Bool("yes") && !ask("\nRemove source %q and all that came from it?", name) {
				return nil, engine.ErrNotConfirmed
			}
			if err := snapshotStorePaths("purge", m.Store.Root, paths); err != nil {
				return nil, err
			}
		}
		return m.Remove(name, purge)
	})
}

// leftOutWhy is the heading for each reason, in the order they are printed.
var leftOutWhy = []struct{ reason, why string }{
	{source.LeftOutNew, "New in the repo"},
	{source.LeftOutKeptBack, "Kept back, you said no to this version"},
	{source.LeftOutNotTaken, "In the repo, you don't have it"},
	{source.LeftOutTaken, "In the repo, but you have an item with this name from somewhere else"},
	{source.LeftOutSameName, "In the repo, but several folders have this name"},
	{source.LeftOutBadName, "In the repo, under a name you have to change (a name here has lowercase letters, digits and dashes)"},
	{source.LeftOutBroken, "In the repo, but it can't be used"},
}

// printLeftOut names what a source holds that is not in the store. With
// reasons, only items left out for one of those, and the text of what they run.
func printLeftOut(name string, items []source.LeftOut, reasons ...string) {
	for _, w := range leftOutWhy {
		if len(reasons) > 0 && !slices.Contains(reasons, w.reason) {
			continue
		}
		var group []source.LeftOut
		for _, it := range items {
			if it.Reason == w.reason {
				group = append(group, it)
			}
		}
		if len(group) == 0 {
			continue
		}
		say("  %s:\n", w.why)
		for _, line := range source.CountByKind(group) {
			say("    %s\n", line)
		}
		for _, it := range group {
			if w.reason == source.LeftOutBadName && it.Kind != domain.KindSettings {
				say("      take it under one of yours:\n        loadout source import %s %s --as <name>\n", safetext.Word(name), source.ItemWord(it.Kind, it.Name))
			}
			printOffered(name, it.Name, it.Settings)
			for _, n := range it.Review {
				what := strings.TrimPrefix(strings.TrimPrefix(n.What, "MCP server "), n.Artifact+" ")
				say("      %s: %s\n", it.Label(), what)
				if len(reasons) > 0 { // a check only names them
					printFiles(n.Files)
				}
			}
			printNeeds(it.Name, it.Needs)
		}
	}
}

// printNeeds names the variables an MCP server is filled from that aren't set
// on this machine, and so what the person still has to do.
func printNeeds(id string, needs []source.Need) {
	var missing, there []string
	for _, n := range needs {
		if n.Set {
			there = append(there, n.Name)
		} else {
			missing = append(missing, n.Name)
		}
	}
	if len(there) > 0 {
		say("      %s needs %s: set on this machine\n", id, strings.Join(there, ", "))
	}
	if len(missing) > 0 {
		say("      %s needs %s: not set here. Set it where your agent starts, never in the store\n", id, strings.Join(missing, ", "))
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

// withSource opens the sources for a command that needs the name of one, as
// the first of at least min arguments.
func withSource(usage string, min int, run func(ctx context.Context, cmd *cli.Command, m *source.Manager, name string) error) cli.ActionFunc {
	return func(ctx context.Context, cmd *cli.Command) error {
		if cmd.Args().Len() < min || cmd.Args().First() == "" {
			return fmt.Errorf("usage: %s", usage)
		}
		m, err := newSourceManager(cmd)
		if err != nil {
			return err
		}
		return run(ctx, cmd, m, cmd.Args().First())
	}
}

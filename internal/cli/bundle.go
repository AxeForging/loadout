package cli

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/urfave/cli/v3"

	"github.com/AxeForging/loadout/internal/build"
	"github.com/AxeForging/loadout/internal/bundle"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/AxeForging/loadout/internal/tempdir"
	"github.com/AxeForging/loadout/internal/wizard"
)

// allArtifactIDs, allProfileNames and allLibraryEntryIDs resolve "export
// everything" into explicit lists for ExportFlat, which — unlike
// Export/ExportArchive — always takes an explicit Selection.
func allArtifactIDs(s *store.Store) []string {
	ids := make([]string, 0, len(s.Manifest.Artifacts))
	for _, a := range s.Manifest.Artifacts {
		ids = append(ids, a.ID)
	}
	return ids
}

func allProfileNames(s *store.Store) []string {
	names, _ := wizard.ListProfiles(s)
	return names
}

func allLibraryEntryIDs(s *store.Store) []string {
	entries, _ := wizard.ListLibrary(s)
	ids := make([]string, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
	}
	return ids
}

// exportName is the store's name as one file name in the current folder: a
// shared store picks its own name, which must not pick the folder too.
func exportName(s *store.Store) string {
	return strings.NewReplacer("/", "-", `\`, "-").Replace(s.Manifest.Name)
}

func bundleCmd() *cli.Command {
	return &cli.Command{
		Name:  "bundle",
		Usage: "Export/import the whole store as one shareable artifact",
		Commands: []*cli.Command{
			{
				Name:  "export",
				Usage: "Export the store as a bundle directory or a single .loadout.tar.gz",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "out", Aliases: []string{"o"}, Usage: "Destination path (default: derived from the store name)"},
					&cli.BoolFlag{Name: "archive", Usage: "Pack into a single .loadout.tar.gz instead of a directory"},
					&cli.BoolFlag{Name: "flat", Usage: "Write a single self-contained YAML document instead of a directory/archive — small enough to paste into a gist or a doc"},
					&cli.StringSliceFlag{Name: "artifacts", Usage: "Only export these artifact IDs (repeatable) — omit to export every artifact"},
					&cli.StringSliceFlag{Name: "profiles", Usage: "Only export these saved profile names (repeatable) — omit to export none unless no selection flag is given at all"},
					&cli.StringSliceFlag{Name: "library", Usage: "Only export these library entry IDs (repeatable) — omit to export none unless no selection flag is given at all"},
					&cli.BoolFlag{Name: "sources", Usage: "Include sources.lock.yaml (only meaningful alongside --artifacts/--profiles/--library)"},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					s, err := openStore(cmd)
					if err != nil {
						return err
					}
					createdBy := "loadout " + build.Version
					out := cmd.String("out")

					artifactIDs := cmd.StringSlice("artifacts")
					profileNames := cmd.StringSlice("profiles")
					libraryIDs := cmd.StringSlice("library")
					selective := len(artifactIDs) > 0 || len(profileNames) > 0 || len(libraryIDs) > 0
					sel := bundle.Selection{
						ArtifactIDs: artifactIDs, ProfileNames: profileNames, LibraryEntryIDs: libraryIDs, Sources: cmd.Bool("sources"),
					}

					if cmd.Bool("flat") {
						if out == "" {
							out = exportName(s) + ".loadout.yaml"
						}
						// ExportFlat always takes an explicit Selection (no
						// built-in "everything" mode like Export/
						// ExportArchive have) — no selection flag at all
						// means resolve "everything" ourselves.
						if !selective {
							sel = bundle.Selection{
								ArtifactIDs:     allArtifactIDs(s),
								ProfileNames:    allProfileNames(s),
								LibraryEntryIDs: allLibraryEntryIDs(s),
								Sources:         true,
							}
						}
						raw, err := bundle.ExportFlat(s, createdBy, sel)
						if err != nil {
							return err
						}
						if err := os.WriteFile(out, raw, 0o644); err != nil {
							return err
						}
						say("Exported to %s\n", out)
						return nil
					}

					if cmd.Bool("archive") {
						if out == "" {
							out = exportName(s) + ".loadout.tar.gz"
						}
						var meta bundle.Meta
						if selective {
							meta, err = bundle.ExportSelectedArchive(s, out, createdBy, sel)
						} else {
							meta, err = bundle.ExportArchive(s, out, createdBy)
						}
						if err != nil {
							return err
						}
						say("Exported %q (%d artifact(s)) to %s\n", meta.Name, meta.Artifacts, out)
						return nil
					}

					if out == "" {
						out = exportName(s) + "-loadout"
					}
					var meta bundle.Meta
					if selective {
						meta, err = bundle.ExportSelected(s, out, createdBy, sel)
					} else {
						meta, err = bundle.Export(s, out, createdBy)
					}
					if err != nil {
						return err
					}
					say("Exported %q (%d artifact(s)) to %s/\n", meta.Name, meta.Artifacts, out)
					say("Share the directory (or commit it to a repo); teammates run 'loadout bundle import <path>'.\n")
					return nil
				},
			},
			{
				Name:      "import",
				Usage:     "Validate a bundle, show the merge plan, apply after confirmation",
				ArgsUsage: "<path>",
				Flags: []cli.Flag{
					&cli.StringFlag{
						Name:  "on-conflict",
						Usage: "What to do when an artifact ID exists locally with different content: skip or overwrite",
						Value: "skip",
					},
					&cli.BoolFlag{
						Name:    "yes",
						Aliases: []string{"y"},
						Usage:   "Apply without the interactive confirmation prompt",
					},
				},
				Action: func(ctx context.Context, cmd *cli.Command) error {
					src := cmd.Args().First()
					if src == "" {
						return fmt.Errorf("usage: loadout bundle import <path>")
					}
					policy := cmd.String("on-conflict")
					if policy != "skip" && policy != "overwrite" {
						return fmt.Errorf("--on-conflict must be skip or overwrite, got %q", policy)
					}
					overwrite := policy == "overwrite"

					s, err := openStore(cmd)
					if err != nil {
						return err
					}
					plan, err := bundle.PlanImport(s, src)
					if err != nil {
						return err
					}
					defer plan.Close()
					defer tempdir.OnEnd(plan.Close)()

					say("Bundle %q by %s (%s)\n", plan.Meta.Name, plan.Meta.CreatedBy, plan.Meta.CreatedAt.Format("2006-01-02"))
					for _, a := range plan.New {
						say("  + %s %s\n", a.Kind, a.ID)
					}
					for _, a := range plan.Conflicts {
						action := "skip (exists locally with different content)"
						if overwrite {
							action = "OVERWRITE local version"
						}
						say("  ! %s %s — %s\n", a.Kind, a.ID, action)
					}
					for _, src := range plan.Sources {
						say("  + source %s (%s)\n", src.Name, src.URL)
					}
					for _, name := range plan.NewProfiles {
						say("  + profile %s\n", name)
					}
					for _, name := range plan.ConflictProfiles {
						action := "skip (exists locally with different content)"
						if overwrite {
							action = "OVERWRITE local version"
						}
						say("  ! profile %s — %s\n", name, action)
					}
					if n := len(plan.NewLibraryEntries); n > 0 {
						noun := "entry"
						if n != 1 {
							noun = "entries"
						}
						say("  + %d custom-instruction library %s\n", n, noun)
					}
					for _, name := range plan.NewGroups {
						say("  + library group %s\n", name)
					}
					for _, name := range plan.ConflictGroups {
						action := "skip (exists locally with different members)"
						if overwrite {
							action = "OVERWRITE local version"
						}
						say("  ! library group %s — %s\n", name, action)
					}
					if len(plan.Identical) > 0 {
						say("  = %d artifact(s) identical, nothing to do\n", len(plan.Identical))
					}
					for _, w := range plan.Warnings {
						say("  ! %s\n", w)
					}
					if plan.Changes(overwrite) == 0 {
						say("Nothing to import.\n")
						return nil
					}

					printReview(plan.Review, overwrite)
					if !cmd.Bool("yes") && !ask("Merge %d item(s) into the store?", plan.Changes(overwrite)) {
						say("Aborted — nothing imported.\n")
						return nil
					}
					var applied []string
					if err := s.Change(func() error {
						if err := snapshotStorePaths("bundle-import", s.Root, plan.OverwritePaths(s, overwrite)); err != nil {
							return err
						}
						var applyErr error
						applied, applyErr = bundle.Apply(s, plan, overwrite)
						return applyErr
					}); err != nil {
						return err
					}
					say("Imported: %s\n", strings.Join(applied, ", "))
					say("Run 'loadout sync' to install into your agents.\n")
					return nil
				},
			},
		},
	}
}

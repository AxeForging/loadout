package cli

import (
	"context"
	"strings"

	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/wizard"
	"github.com/urfave/cli/v3"
)

func wizardCmd() *cli.Command {
	return &cli.Command{
		Name:    "wizard",
		Aliases: []string{"create"},
		Usage:   "Guided builder: turn your stack and conventions into skills, instructions and commands",
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:  "preset",
				Usage: "Start from a preset (" + strings.Join(wizard.Presets(), ", ") + ") instead of the interactive questionnaire",
			},
			&cli.StringFlag{
				Name:  "answers",
				Usage: "Answers YAML file (question ID → value) for non-interactive runs",
			},
			&cli.StringFlag{
				Name:  "profile",
				Usage: "Start from a saved profile (see 'loadout profile list') instead of the interactive questionnaire",
			},
			&cli.StringFlag{
				Name:  "save-profile",
				Usage: "Save the resulting answers as a named profile in the store for reuse across projects or teams",
			},
			&cli.BoolFlag{
				Name:    "yes",
				Aliases: []string{"y"},
				Usage:   "Write to the store without the final confirmation prompt",
			},
			&cli.BoolFlag{
				Name:  "ai",
				Usage: "After generating, deepen testing/conventions/toolchain docs for your exact stack using a logged-in headless agent (no API key)",
			},
			&cli.StringFlag{
				Name:  "runner",
				Usage: "Which headless agent to use for --ai: claude, codex, agy or gemini (default: first available)",
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			s, err := openStore(cmd)
			if err != nil {
				return err
			}

			answers := wizard.Answers{}
			nonInteractive := false
			if preset := cmd.String("preset"); preset != "" {
				loaded, err := wizard.LoadPreset(preset)
				if err != nil {
					return err
				}
				answers = answers.Merge(loaded)
				nonInteractive = true
			}
			if profile := cmd.String("profile"); profile != "" {
				loaded, err := wizard.LoadProfile(s, profile)
				if err != nil {
					return err
				}
				answers = answers.Merge(loaded)
				nonInteractive = true
			}
			if file := cmd.String("answers"); file != "" {
				loaded, err := wizard.LoadAnswers(file)
				if err != nil {
					return err
				}
				answers = answers.Merge(loaded)
				nonInteractive = true
			}
			if !nonInteractive {
				collected, err := collectAnswers()
				if err != nil {
					return err
				}
				answers = answers.Merge(collected)
			}

			if name := cmd.String("save-profile"); name != "" {
				if err := wizard.SaveProfile(s, name, answers); err != nil {
					return err
				}
				say("Saved profile %q — reuse it with:\n        loadout wizard --profile %s\n", name, safetext.Word(name))
			}

			create, skip := wizard.Plan(s, answers)
			if len(create) == 0 {
				say("Nothing to generate — every artifact these answers produce already exists.\n")
				return nil
			}
			say("The wizard will create %d artifact(s) in the store:\n", len(create))
			for _, id := range create {
				say("  + %s\n", id)
			}
			for _, id := range skip {
				say("  ~ %s exists — will be left untouched\n", id)
			}
			for _, w := range wizard.NameWarnings(answers) {
				say("  ! %s\n", w)
			}

			if !cmd.Bool("yes") && !ask("Write these to the store?") {
				say("Aborted — nothing written.\n")
				return nil
			}
			g, err := wizard.Generate(s, answers)
			if err != nil {
				return err
			}
			say("Created %d artifact(s).\n", len(g.Created))

			if cmd.Bool("ai") {
				if err := enrichWithAI(ctx, cmd, s, answers, g); err != nil {
					say("AI enrichment skipped: %v (the generated templates are fully usable as-is)\n", err)
				}
			}
			say("Review them in the store, then run 'loadout sync' to install into your agents.\n")
			return nil
		},
	}
}

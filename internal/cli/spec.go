package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/AxeForging/loadout/internal/sdd"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

func specCmd() *cli.Command {
	return &cli.Command{
		Name:      "spec",
		Usage:     "Spec-driven development: numbered specs with checklists in files or GitHub issues",
		ArgsUsage: "<subcommand>",
		Commands: []*cli.Command{
			specSubCmd("init", "Scaffold the next free NNN-<name>.md spec (and its tracking issue on the github backend)", "<short-name>", specInitAction,
				&cli.StringFlag{Name: "backend", Usage: "Persist the checklist backend for this project: local or github"},
				&cli.StringSliceFlag{Name: "label", Usage: "Label for created issues (github backend); repeatable"},
				yesToIssue()),
			specSubCmd("list", "List specs with checklist progress", "", specListAction),
			specSubCmd("status", "Show checklist progress (all specs, or one)", "[spec]", specStatusAction,
				&cli.BoolFlag{Name: "json", Usage: "Machine-readable output"},
				&cli.BoolFlag{Name: "require-complete", Usage: "Exit non-zero when any step is open (CI gate)"}),
			specSubCmd("check", "Mark a step done (idempotent)", "<spec> <step-id>",
				func(ctx context.Context, cmd *cli.Command) error { return specSetAction(ctx, cmd, true) }, yesToIssue()),
			specSubCmd("uncheck", "Mark a step open again (idempotent)", "<spec> <step-id>",
				func(ctx context.Context, cmd *cli.Command) error { return specSetAction(ctx, cmd, false) }, yesToIssue()),
			specSubCmd("sync", "Reconcile a spec's checklist with its GitHub issue (github backend)", "<spec>", specSyncAction,
				&cli.BoolFlag{Name: "from-local", Usage: "Resolve check-state divergence from the local file"},
				&cli.BoolFlag{Name: "from-github", Usage: "Resolve check-state divergence from the issue"},
				yesToIssue()),
		},
	}
}

// specSubCmd builds one spec subcommand: every one takes --dir plus its own
// extra flags.
func specSubCmd(name, usage, argsUsage string, action cli.ActionFunc, extra ...cli.Flag) *cli.Command {
	flags := append([]cli.Flag{&cli.StringFlag{
		Name:  "dir",
		Usage: "Specs directory relative to the project root",
		Value: sdd.DefaultDir,
	}}, extra...)
	return &cli.Command{Name: name, Usage: usage, ArgsUsage: argsUsage, Flags: flags, Action: action}
}

// specEnv is the resolved project context every spec subcommand needs.
type specEnv struct {
	root    string // project root (git walk-up)
	dir     string // absolute specs dir
	cfg     sdd.Config
	backend sdd.Backend
}

func specSetup(cmd *cli.Command) (*specEnv, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	root, err := sdd.FindProjectRoot(cwd)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, cmd.String("dir"))
	if inside, err := filepath.Rel(root, dir); err == nil && filepath.IsLocal(inside) {
		if err := store.CheckFile(root, filepath.Join(dir, sdd.ConfigFile)); err != nil {
			return nil, err
		}
	}
	cfg, err := sdd.LoadConfig(dir)
	if err != nil {
		return nil, err
	}
	env := &specEnv{root: root, dir: dir, cfg: cfg}
	if cfg.Backend == sdd.BackendGitHub {
		env.backend = env.github(cmd)
	} else {
		env.backend = &sdd.LocalBackend{Dir: dir}
	}
	return env, nil
}

func (e *specEnv) github(cmd *cli.Command) *sdd.GitHubBackend {
	return &sdd.GitHubBackend{Dir: e.dir, ProjectRoot: e.root, Config: &e.cfg, Confirm: func(what string, issue int, repo string) bool {
		return cmd.Bool("yes") || ask("%s issue #%d in the GitHub repository %s, with your account?", what, issue, repo)
	}}
}

func (e *specEnv) specs() ([]sdd.SpecInfo, error) { return sdd.ListSpecs(e.dir, e.cfg) }

func (e *specEnv) resolve(ref string) (sdd.SpecInfo, error) {
	if ref == "" {
		return sdd.SpecInfo{}, fmt.Errorf("which spec? pass a number (007) or name fragment (sdd-workflow)")
	}
	specs, err := e.specs()
	if err != nil {
		return sdd.SpecInfo{}, err
	}
	return sdd.Resolve(specs, ref)
}

func specInitAction(ctx context.Context, cmd *cli.Command) error {
	name := cmd.Args().First()
	if name == "" {
		return fmt.Errorf("usage: loadout spec init <short-name>")
	}
	env, err := specSetup(cmd)
	if err != nil {
		return err
	}
	if b := cmd.String("backend"); b != "" {
		env.cfg.Backend = b
		if labels := cmd.StringSlice("label"); len(labels) > 0 {
			env.cfg.Labels = labels
		}
		if b != sdd.BackendLocal && b != sdd.BackendGitHub {
			return fmt.Errorf("unknown backend %q (local or github)", b)
		}
		if err := os.MkdirAll(env.dir, 0o755); err != nil {
			return err
		}
		if err := env.cfg.Save(env.dir); err != nil {
			return err
		}
	}

	spec, err := sdd.CreateSpec(env.dir, name)
	if err != nil {
		return err
	}
	say("Created %s\n", spec.Path)

	if env.cfg.Backend == sdd.BackendGitHub {
		body, err := sdd.ReadSpec(spec)
		if err != nil {
			return err
		}
		issue, err := openIssue(ctx, cmd, env, spec, body)
		if err != nil {
			return fmt.Errorf("spec file created, but issue creation failed: %w", err)
		}
		if issue > 0 {
			say("Opened tracking issue #%d (%s)\n", issue, env.cfg.Repo)
		}
	}
	say("Fill in the sections, then track steps with 'loadout spec check'.\n")
	return nil
}

func yesToIssue() cli.Flag {
	return &cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Open or change the GitHub issue without asking"}
}

// openIssue opens a spec's tracking issue after a yes. The project's sdd.yaml
// says in which repository, and a project can come from anyone, so the question
// names it. 0 means the answer was no.
func openIssue(ctx context.Context, cmd *cli.Command, env *specEnv, spec sdd.SpecInfo, body []byte) (int, error) {
	gb := env.github(cmd)
	repo, err := gb.Repo(ctx)
	if err != nil {
		return 0, err
	}
	if !cmd.Bool("yes") && !ask("Open an issue with the text of %s in the GitHub repository %s, with your account?", spec.Name, repo) {
		say("No issue opened. Later: 'loadout spec sync %d' (--yes doesn't ask).\n", spec.Number)
		return 0, nil
	}
	return gb.CreateIssue(ctx, spec, body)
}

func specListAction(ctx context.Context, cmd *cli.Command) error {
	env, err := specSetup(cmd)
	if err != nil {
		return err
	}
	specs, err := env.specs()
	if err != nil {
		return err
	}
	if len(specs) == 0 {
		say("No specs in %s yet — start one with 'loadout spec init <short-name>'.\n", env.dir)
		return nil
	}
	w := table()
	sayTo(w, "SPEC\tSTEPS\tBACKEND\n")
	for _, s := range specs {
		done, total, err := stepCounts(ctx, env, s)
		progress := fmt.Sprintf("%d/%d", done, total)
		if err != nil {
			progress = "?"
		}
		where := env.cfg.Backend
		if s.Issue > 0 {
			where = fmt.Sprintf("github #%d", s.Issue)
		}
		sayTo(w, "%s\t%s\t%s\n", s.Name, progress, where)
	}
	return w.Flush()
}

func stepCounts(ctx context.Context, env *specEnv, s sdd.SpecInfo) (done, total int, err error) {
	steps, err := env.backend.Steps(ctx, s)
	if err != nil {
		return 0, 0, err
	}
	for _, st := range steps {
		if st.Done {
			done++
		}
	}
	return done, len(steps), nil
}

func specStatusAction(ctx context.Context, cmd *cli.Command) error {
	env, err := specSetup(cmd)
	if err != nil {
		return err
	}
	var specs []sdd.SpecInfo
	if ref := cmd.Args().First(); ref != "" {
		s, err := env.resolve(ref)
		if err != nil {
			return err
		}
		specs = []sdd.SpecInfo{s}
	} else if specs, err = env.specs(); err != nil {
		return err
	}

	type row struct {
		Spec  string     `json:"spec"`
		Done  int        `json:"done"`
		Total int        `json:"total"`
		Steps []sdd.Step `json:"steps"`
	}
	var rows []row
	incomplete := 0
	for _, s := range specs {
		steps, err := env.backend.Steps(ctx, s)
		if err != nil {
			return fmt.Errorf("%s: %w", s.Name, err)
		}
		r := row{Spec: s.Name, Total: len(steps), Steps: steps}
		for _, st := range steps {
			if st.Done {
				r.Done++
			}
		}
		incomplete += r.Total - r.Done
		rows = append(rows, r)
	}

	if cmd.Bool("json") {
		if err := writeJSON(rows); err != nil {
			return err
		}
	} else {
		for _, r := range rows {
			say("%s — %d/%d done\n", r.Spec, r.Done, r.Total)
			for _, st := range r.Steps {
				box := "[ ]"
				if st.Done {
					box = "[x]"
				}
				say("  %s %s  (%s)\n", box, st.Text, st.ID)
			}
		}
	}
	if cmd.Bool("require-complete") && incomplete > 0 {
		return fmt.Errorf("%d step(s) still open", incomplete)
	}
	return nil
}

func specSetAction(ctx context.Context, cmd *cli.Command, done bool) error {
	ref, stepID := cmd.Args().Get(0), cmd.Args().Get(1)
	if ref == "" || stepID == "" {
		if !done {
			return fmt.Errorf("usage: loadout spec uncheck <spec> <step-id>")
		}
		return fmt.Errorf("usage: loadout spec check <spec> <step-id>")
	}
	env, err := specSetup(cmd)
	if err != nil {
		return err
	}
	spec, err := env.resolve(ref)
	if err != nil {
		return err
	}
	changed, err := env.backend.SetStep(ctx, spec, stepID, done)
	if err != nil {
		return err
	}
	state := "open"
	if done {
		state = "done"
	}
	if changed {
		say("%s: %s → %s\n", spec.Name, stepID, state)
	} else {
		say("%s: %s already %s\n", spec.Name, stepID, state)
	}
	return nil
}

func specSyncAction(ctx context.Context, cmd *cli.Command) error {
	env, err := specSetup(cmd)
	if err != nil {
		return err
	}
	if env.cfg.Backend != sdd.BackendGitHub {
		return fmt.Errorf("spec sync only applies to the github backend (this project uses %q)", env.cfg.Backend)
	}
	spec, err := env.resolve(cmd.Args().First())
	if err != nil {
		return err
	}
	fromLocal, fromGitHub := cmd.Bool("from-local"), cmd.Bool("from-github")
	if fromLocal && fromGitHub {
		return fmt.Errorf("pick one direction: --from-local or --from-github")
	}

	body, err := sdd.ReadSpec(spec)
	if err != nil {
		return err
	}
	localSteps, err := sdd.ParseSteps(body)
	if err != nil {
		return err
	}
	gb := env.github(cmd)

	if spec.Issue == 0 {
		issue, err := openIssue(ctx, cmd, env, spec, body)
		if err != nil || issue == 0 {
			return err
		}
		say("Linked %s to new tracking issue #%d\n", spec.Name, issue)
		return nil
	}

	remoteSteps, err := gb.Steps(ctx, spec)
	if err != nil {
		return err
	}
	rep := sdd.Compare(localSteps, remoteSteps)
	if rep.InSync() {
		say("%s is in sync with issue #%d\n", spec.Name, spec.Issue)
		return nil
	}

	switch {
	case fromLocal:
		if err := gb.SetBody(ctx, spec, body); err != nil {
			return err
		}
		say("Pushed local spec (structure + state) to issue #%d\n", spec.Issue)
	case fromGitHub:
		lb := &sdd.LocalBackend{Dir: env.dir}
		for _, d := range rep.StateDiffs {
			if _, err := lb.SetStep(ctx, spec, d.ID, d.RemoteDone); err != nil {
				return err
			}
		}
		say("Pulled %d step state(s) from issue #%d into %s\n", len(rep.StateDiffs), spec.Issue, spec.Path)
	case len(rep.StateDiffs) > 0:
		say("Check-state divergence — loadout will not guess a direction:\n")
		for _, d := range rep.StateDiffs {
			say("  %s\n", d.Describe())
		}
		return fmt.Errorf("re-run with --from-local or --from-github")
	default: // structure changed, states agree: structure always flows local → github
		if err := gb.SetBody(ctx, spec, body); err != nil {
			return err
		}
		say("Pushed checklist structure to issue #%d\n", spec.Issue)
	}
	return nil
}

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/share"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/urfave/cli/v3"
)

func shareCmd() *cli.Command {
	return &cli.Command{
		Name:      "share",
		Usage:     "Put items of your store into a git repo that others can follow; shows everything first, and asks before it sends",
		ArgsUsage: "<url | owner/repo> [item ...]",
		Description: "Name the items the first time. After that, 'loadout share <url>' brings the ones the repo has up to date with yours.\n" +
			"It makes a commit on this machine, then asks again before it sends it. Only the items you chose go out.",
		Flags: []cli.Flag{
			&cli.BoolFlag{Name: "all", Usage: "Share every item that isn't from someone else's repo"},
			&cli.StringSliceFlag{Name: "remove", Usage: "Take this item out of the repo; repeatable"},
			&cli.StringSliceFlag{Name: "not-secret", Usage: "Share this item although something in it looks like a secret, because it is none; repeatable"},
			&cli.BoolFlag{Name: "force", Usage: "Put yours in place of what somebody else changed in the repo"},
			&cli.StringFlag{Name: "message", Aliases: []string{"m"}, Usage: "The commit's message (default: names the items)"},
			&cli.BoolFlag{Name: "yes", Aliases: []string{"y"}, Usage: "Make the commit without asking; it stays on this machine unless you add --push"},
			&cli.BoolFlag{Name: "push", Usage: "Send the commit without asking"},
			&cli.BoolFlag{Name: "dry-run", Usage: "Show what would be shared, and stop"},
			&cli.BoolFlag{Name: "json", Usage: "Print a stable JSON document on stdout and ask nothing: without --yes only the plan"},
		},
		Action: runShare,
	}
}

func runShare(ctx context.Context, cmd *cli.Command) error {
	m, err := newSourceManager(cmd)
	if err != nil {
		return err
	}
	sharer := share.For(m)
	if cmd.Args().First() == "" {
		return printShares(ctx, cmd, sharer)
	}
	exp, err := repoAddress(cmd.Args().First(), "", "")
	if err != nil {
		return err
	}
	if exp.Ref != "" || exp.Subdir != "" {
		return fmt.Errorf("share with the whole repo, not a page in it:\n  loadout share %s", safetext.Word(exp.URL))
	}
	if cmd.Bool("push") && !cmd.Bool("yes") && cmd.Bool("json") {
		return errors.New("--json asks nothing, so --push needs --yes with it")
	}
	req := share.Request{
		URL: exp.URL, Items: cmd.Args().Tail(), All: cmd.Bool("all"), Remove: cmd.StringSlice("remove"),
		NotSecret: cmd.StringSlice("not-secret"), Force: cmd.Bool("force"), Message: cmd.String("message"),
	}
	plan, err := sharer.Plan(ctx, req)
	if errors.Is(err, share.ErrNothingChosen) {
		return fmt.Errorf("%w\n%s", err, ownItems(m))
	}
	if err != nil {
		return err
	}
	doc := shareDoc{Plan: plan}
	if cmd.Bool("json") {
		err := doc.carryOut(ctx, cmd)
		if jsonErr := writeJSON(doc); jsonErr != nil {
			return jsonErr
		}
		return err
	}
	printShare(plan)
	if plan.Changes() == 0 {
		if len(plan.LeftOut) > 0 {
			say("Nothing was committed or sent: only what is named above is different in the repo, and it was held back.\n")
		} else {
			say("Nothing to share: the repo has it all like this already.\n")
		}
		return leftOutError(plan)
	}
	if cmd.Bool("dry-run") {
		say("\nDry run: nothing was committed or sent.\n")
		return nil
	}
	if !cmd.Bool("yes") && !ask("\nMake this commit? It stays on this machine for now.") {
		say("Nothing was committed or sent.\n")
		return nil
	}
	commit, err := plan.Commit(ctx)
	if err != nil {
		return err
	}
	say("Committed %.10s on this machine, in %s\n", commit, plan.Folder())
	if !cmd.Bool("push") && (cmd.Bool("yes") || !ask("Send it to %s, branch %s?%s", plan.Address, plan.Branch, readers(plan))) {
		say("Nothing was sent. Run it again to send it%s.\n", map[bool]string{true: ", with --push"}[cmd.Bool("yes")])
		return leftOutError(plan)
	}
	if err := plan.Push(ctx); err != nil {
		return wayOn(err, plan)
	}
	say("Sent to %s, branch %s. Others take it with:\n        loadout source add %s\n", plan.Address, plan.Branch, safetext.Word(exp.URL))
	return leftOutError(plan)
}

// shareDoc is 'loadout share --json'.
type shareDoc struct {
	*share.Plan
	Commit string `json:"commit"` // "" when none was made
	Sent   bool   `json:"sent"`
}

func (d *shareDoc) carryOut(ctx context.Context, cmd *cli.Command) (err error) {
	if d.Changes() == 0 || cmd.Bool("dry-run") || !cmd.Bool("yes") {
		return nil
	}
	if d.Commit, err = d.Plan.Commit(ctx); err != nil {
		return err
	}
	if cmd.Bool("push") {
		if err := d.Push(ctx); err != nil {
			return wayOn(err, d.Plan)
		}
		d.Sent = true
	}
	return leftOutError(d.Plan)
}

func printShares(ctx context.Context, cmd *cli.Command, sharer *share.Sharer) error {
	known, err := sharer.Known(ctx)
	if err != nil {
		return err
	}
	if cmd.Bool("json") {
		return writeJSON(map[string][]string{"addresses": known})
	}
	if len(known) == 0 {
		return errors.New("usage: loadout share <url | owner/repo> <item ...>")
	}
	say("You share with:\n")
	for _, address := range known {
		say("  %s\n", address)
	}
	say("Bring one up to date with 'loadout share <url>'.\n")
	return nil
}

func ownItems(m *source.Manager) string {
	var own []string
	for _, a := range m.Store.Manifest.Artifacts {
		if from, _ := a.CameFrom(); from == "" {
			own = append(own, source.KindWord(a.Kind)+" "+a.ID)
		}
	}
	if len(own) == 0 {
		return "Your store has no items of your own yet."
	}
	return "Yours: " + strings.Join(own, ", ")
}

var shareSigns = map[string]string{share.New: "+", share.Changed: "~", share.Removed: "-", share.Same: "="}

var shareStates = map[string]string{share.New: "new", share.Changed: "changed", share.Removed: "goes out of the repo", share.Same: "the repo has it like this already"}

// printShare shows everything that would go out, then to whom.
func printShare(p *share.Plan) {
	for _, it := range p.Items {
		from := ""
		if it.From != "" && it.State != share.Same {
			from = ", from someone else's repo: " + it.From
		}
		if it.Yours != "" && it.Yours != it.ID {
			from = " (your " + it.Yours + ")" + from
		}
		say("  %s %s %s: %s%s\n", shareSigns[it.State], source.KindWord(it.Kind), it.ID, shareStates[it.State], from)
	}
	if len(p.LeftOut) > 0 {
		say("Not shared:\n")
	}
	for _, l := range p.LeftOut {
		say("  ! %s %s%s\n", source.KindWord(l.Kind), l.ID, where(l))
		printTheirs(l)
	}
	if len(p.Stays) > 0 {
		names := make([]string, len(p.Stays))
		for i, it := range p.Stays {
			names[i] = source.KindWord(it.Kind) + " " + it.ID
		}
		say("Also in the repo, stays as it is: %s\n", strings.Join(names, ", "))
	}
	if p.Changes() == 0 {
		return
	}
	if p.ListAnew {
		say("\nThe loadout.yaml of the repo is written anew: comments in it go%s.\n", listLoses(p))
	}
	say("\nThis is all that changes in the repo:\n")
	for _, f := range p.Files {
		run := ""
		if f.Executable {
			run = ", can be run"
		}
		if f.Diff == "" {
			say("%s: %s, %d bytes%s\n", f.Path, map[string]string{share.New: "new", share.Changed: "changed", share.Removed: "goes"}[f.State], f.Bytes, run)
			continue
		}
		if run != "" {
			say("%s%s\n", f.Path, run)
		}
		say("%s", multiline(f.Diff))
	}
	say("\nTo:      %s, branch %s\n", p.Address, p.Branch)
	switch p.Public {
	case share.Everyone:
		say("Readers: ANYONE can read this repo\n")
	case share.NotAll:
		say("Readers: only people with access to this repo\n")
	case share.CantTell:
		say("Readers: can't tell whether anyone can read this repo\n")
	}
	if p.Author != "" {
		say("As:      %s\n", p.Author)
	}
	say("Message: %s\n", p.Message)
}

func readers(p *share.Plan) string {
	if p.Public == share.Everyone {
		return " Anyone can read it there."
	}
	return ""
}

func where(l share.LeftOut) string {
	out := ": " + l.Why
	switch {
	case l.Setting != "":
		out = ", setting " + l.Setting + out
	case l.Line > 0:
		out = fmt.Sprintf(": %s, line %d, %s", l.File, l.Line, l.Why)
	case l.File != "":
		out = ": " + l.File + " " + l.Why
	}
	switch {
	case l.Secret:
		out += ". Write ${NAME} there instead, or if it is no secret: --not-secret " + safetext.Word(l.ID)
	case l.Theirs && len(l.Take) == 0:
		out += ". --force does it all the same"
	}
	return out
}

// printTheirs says how to bring together what somebody else changed in the
// repo and what the person has.
func printTheirs(l share.LeftOut) {
	if len(l.Take) == 0 {
		if l.ThenShare != "" {
			say("      To share this one:\n        %s\n", l.ThenShare)
		}
		return
	}
	what := "To take theirs"
	if l.ThenShare != "" {
		what += ", next to yours"
	}
	say("      %s:\n", what)
	for _, command := range l.Take {
		say("        %s\n", command)
	}
	if l.ThenShare != "" {
		say("      Put into it what you want of yours, then:\n        %s\n", l.ThenShare)
	}
	say("      Or put yours in its place, with --force\n")
}

// listLoses names the fields that go with the comments.
func listLoses(p *share.Plan) string {
	if len(p.ListLoses) == 0 {
		return ""
	}
	return ", and what loadout doesn't know: " + strings.Join(p.ListLoses, ", ")
}

// leftOutError lets a script notice that not everything was shared.
func leftOutError(p *share.Plan) error {
	if len(p.LeftOut) == 0 {
		return nil
	}
	return fmt.Errorf("%d thing(s) not shared (named above)", len(p.LeftOut))
}

// wayOn adds to a refused send what the person can do now.
func wayOn(err error, p *share.Plan) error {
	if !errors.Is(err, share.ErrCantWrite) {
		return err
	}
	var ids []string
	for _, it := range p.Items {
		if it.State == share.New || it.State == share.Changed {
			ids = append(ids, it.ID)
		}
	}
	send := ""
	if len(ids) > 0 {
		send = "\n- or send a file:\n        loadout bundle export --archive --artifacts " + safetext.Word(strings.Join(ids, ","))
	}
	return fmt.Errorf("%w\nWhat you can do:\n- ask its owner to let you write there, then run this again\n- or share with a repo of your own: loadout share <its address> <items> (on GitHub, 'Fork' makes you one)%s", err, send)
}

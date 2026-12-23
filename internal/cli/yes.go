package cli

import (
	"fmt"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/urfave/cli/v3"
)

// yesFlag answers the one question about everything that runs nothing.
func yesFlag() cli.Flag {
	return &cli.BoolFlag{
		Name:    "yes",
		Aliases: []string{"y"},
		Usage:   "Apply without asking; what runs something or loosens permissions still needs --allow",
	}
}

// allowFlag is the yes to one item that runs something.
func allowFlag() cli.Flag {
	return &cli.StringSliceFlag{
		Name:  "allow",
		Usage: "Say yes to an item that runs something or loosens permissions, by name, as it is in the store now; for a switch also to taking away one that protects something; repeatable",
	}
}

// answers is the CLI side of the engine's confirmation gate: one question
// for the rest of the plan, then one for each item that runs something or
// loosens permissions, and for each whose removal takes protection away. A no
// to the first ends it. rp is what a switch uninstalls, or nil.
func answers(cmd *cli.Command, p *engine.Plan, rp *engine.RemovalPlan) bool {
	if rp == nil {
		rp = &engine.RemovalPlan{}
	}
	goes := rp.Asks(p)
	waits := func(it engine.Item) bool {
		return slices.ContainsFunc(goes, func(a engine.Ask) bool { return a.Artifact.ID == it.Artifact.ID })
	}
	asks, rest := p.Asks(), 0
	for _, it := range rp.Items {
		if !waits(it) {
			rest++
		}
	}
	for _, it := range p.Changes() {
		if !p.Waits(it) {
			rest++
		}
	}
	yes := cmd.Bool("yes")
	if rest > 0 && !yes && !ask("\nApply %d change(s)?", rest) {
		return false
	}
	agreed := yes || rest > 0 || len(asks)+len(goes) == 0 // only --use to remember
	said := map[string]bool{}                             // by the review above the first question
	for _, n := range append(p.Review(), rp.Review(p)...) {
		said[saidKey(n)] = true
	}
	allows := func(a engine.Ask, question, where string) bool {
		if slices.Contains(cmd.StringSlice("allow"), a.Artifact.ID) {
			return true
		}
		if yes {
			return false
		}
		if slices.ContainsFunc(a.Review, func(n review.Notice) bool { return !said[saidKey(n)] }) {
			for _, n := range a.Review { // all of it: a script stands below one line for several
				printNotice(n)
			}
		}
		if a.Again {
			question = "It changed since your last yes. " + question
		}
		return ask("\n%s %s %s %s %s?", question, a.Artifact.Kind, a.Artifact.ID, where, a.Where())
	}
	for _, a := range asks {
		if allows(a, "Install", "in") {
			p.Allow(a.Artifact.ID)
			agreed = true
		}
	}
	// Afresh: what was just agreed to can protect the same.
	for _, a := range rp.Asks(p) {
		if allows(a, "It protects something. Remove", "from") {
			rp.Allow(a.Artifact.ID)
			agreed = true
		}
	}
	return agreed
}

// saidKey tells apart what a notice shows, its files and who gets them too.
func saidKey(n review.Notice) string {
	key := fmt.Sprintf("%q %q %q", n.Artifact, n.Does, n.What)
	for _, f := range n.Files {
		key += fmt.Sprintf(" %q %q %q", f.Name, f.SHA256, f.Agents)
	}
	return key
}

// waitingError names what was left out for want of a yes. A person who just
// said no knows; a script has to notice.
func waitingError(cmd *cli.Command, p *engine.Plan, rp *engine.RemovalPlan) error {
	names := make([]string, 0, len(p.Waiting))
	for _, a := range p.Waiting {
		why := "needs a yes of its own"
		if a.Again {
			why = "changed since your last yes"
		}
		say("  ! not installed: %s %s: %s\n", a.Artifact.Kind, a.Artifact.ID, why)
		names = append(names, a.Artifact.ID)
	}
	if rp != nil {
		for _, a := range rp.Waiting {
			say("  ! not removed: %s %s: it protects something, and taking that away needs a yes of its own\n", a.Artifact.Kind, a.Artifact.ID)
			names = append(names, a.Artifact.ID)
		}
	}
	if len(names) == 0 || !cmd.Bool("yes") {
		return nil
	}
	return fmt.Errorf("%d item(s) run something, loosen permissions or take protection away, and were left out; check them above, then add: --allow %s", len(names), safetext.Word(strings.Join(names, ",")))
}

package cli

import (
	"fmt"

	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/urfave/cli/v3"
)

// useFlag says whose value counts for a setting.
func useFlag() cli.Flag {
	return &cli.StringSliceFlag{
		Name:  "use",
		Usage: "Pick a setting's value: <setting>=<item> takes that item's, also over your own; <item> wherever items disagree; repeatable",
	}
}

// printClashes names the settings that items in the store disagree about.
func printClashes(p *engine.Plan) {
	for _, c := range p.Clashes {
		switch {
		case c.Chosen == "" && c.Gone != "":
			say("  ! choose %s: %s — you chose %s, and it doesn't set this any more. Take another one's value?\n", c.Agent, c.Key, c.Gone)
		case c.Chosen == "":
			say("  ! choose %s: %s — items in your store disagree, so none of them is written:\n", c.Agent, c.Key)
		case c.Changed:
			say("  ~ %s: %s — %s, which you chose for this, has a new value: %s\n", c.Agent, c.Key, c.Chosen, optionOf(c, c.Chosen).Value)
			continue
		default:
			continue
		}
		for _, o := range c.Options {
			say("         %s from %s: --use %s\n", o.Value, whose(o), safetext.Word(c.Key+"="+o.Item))
		}
	}
}

func optionOf(c engine.Clash, item string) engine.Option {
	for _, o := range c.Options {
		if o.Item == item {
			return o
		}
	}
	return engine.Option{}
}

func whose(o engine.Option) string {
	if o.Source == "" {
		return o.Item + " (your own)"
	}
	return o.Item + " (from " + o.Source + ")"
}

// undecidedError makes a script notice that settings were left out. A person
// has just read it.
func undecidedError(cmd *cli.Command, p *engine.Plan) error {
	n := len(p.Undecided())
	if n == 0 || !cmd.Bool("yes") {
		return nil
	}
	return fmt.Errorf("%d setting(s) left out: items in the store disagree about them (named above); choose with --use <setting>=<item>", n)
}

// printSettings lists what an item changes in a settings file.
func printSettings(changes []engine.SettingChange, notes []string) {
	for _, c := range changes {
		switch {
		case c.List:
			if c.To != "" {
				say("         %s: adds %s\n", c.Key, c.To)
			}
			if c.From != "" {
				say("         %s: takes out %s\n", c.Key, c.From)
			}
		case c.To == "":
			say("         %s: goes, there was nothing before\n", c.Key)
		case c.From == "":
			say("         %s: %s\n", c.Key, c.To)
		default:
			say("         %s: %s -> %s\n", c.Key, c.From, c.To)
		}
	}
	for _, n := range notes {
		say("         ! %s\n", n)
	}
}

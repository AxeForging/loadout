package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/engine"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/source"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/urfave/cli/v3"
)

// adoptSettings lists the settings in an agent's own file, or puts the ones
// named into the store. Nothing is chosen for the person.
func adoptSettings(ctx context.Context, cmd *cli.Command, eng *engine.Engine, agent domain.AgentID) error {
	names := cmd.StringSlice("settings")
	if len(names) == 0 {
		if cmd.IsSet("as") {
			return fmt.Errorf("--as says where the settings go: name them with --settings")
		}
		own, err := eng.OwnSettings(ctx, agent)
		if err != nil {
			return err
		}
		if cmd.Bool("json") {
			return writeJSON(own)
		}
		if len(own.Settings) == 0 {
			say("%s sets nothing.\n", own.File)
			return nil
		}
		say("Settings in %s:\n", own.File)
		if err := printSettingRows("  ", own.Settings, "in your store"); err != nil {
			return err
		}
		say("\nNothing is chosen for you. Put some into the store:\n        loadout adopt --agent %s --settings <name>,<name>\n", safetext.Word(string(agent)))
		return nil
	}
	if cmd.Bool("json") {
		return fmt.Errorf("--json prints the settings there are, so it can't go with --settings")
	}
	p, err := eng.PlanAdoptSettings(ctx, agent, cmd.String("as"), names)
	if err != nil {
		return err
	}
	where := "a new item"
	if !p.New {
		where = "the item"
	}
	say("From %s into %s %q of the store:\n", p.Own.File, where, p.Item)
	if err := printSettingRows("  ", p.Chosen, ""); err != nil {
		return err
	}
	say("Whoever you share the store with can read them. %s itself stays as it is.\n", p.Own.File)
	if cmd.Bool("dry-run") {
		say("Dry run — nothing written.\n")
		return nil
	}
	var done bool
	err = eng.ApplyAdoptSettings(ctx, p, func(p *engine.SettingsAdoption) bool {
		done = cmd.Bool("yes") || ask("\nPut %d setting(s) into the store?", len(p.Chosen))
		return done
	})
	if !done && errors.Is(err, engine.ErrNotConfirmed) {
		say("Nothing written.\n")
		return nil
	}
	if err != nil {
		return err
	}
	say("Put into %q. Others get it with your store, or from a repo of it they follow.\n", p.Item)
	return nil
}

// printSettingRows is a table of settings; taken is what to say of the ones
// that are taken already.
func printSettingRows(indent string, list []settings.Setting, taken string) error {
	w := table()
	for _, s := range list {
		value, note := s.Value, ""
		switch {
		case s.Refused != "":
			value, note = "", "can't be shared: it "+s.Refused
		case s.Taken && taken != "":
			note = taken
		case s.Runs:
			note = "runs or allows something"
		}
		sayTo(w, "%s%s\t%s\t%s", indent, s.Agent, s.Name, value)
		if note != "" {
			sayTo(w, "\t%s", note)
		}
		sayTo(w, "\n")
	}
	return w.Flush()
}

// printOffered lists the settings a source's item has to choose from.
func printOffered(from, item string, list []settings.Setting) {
	if len(list) == 0 {
		return
	}
	_ = printSettingRows("      ", list, "you have it")
	printChoose(from, item)
}

// printChoose says how to take settings of a source's item.
func printChoose(from, item string) {
	if store.ValidateName(item) != nil {
		say("      choose some, or all, and a name of yours:\n        loadout source import %s %s --settings <name>,<name> --as <name>\n", safetext.Word(from), source.ItemWord(domain.KindSettings, item))
		return
	}
	say("      choose some, or all:\n        loadout source import %s %s --settings <name>,<name>\n", safetext.Word(from), source.ItemWord(domain.KindSettings, item))
}

// printInstruction shows the text of an instruction that was just taken: it
// steers an agent that can run things. It prints nothing for other kinds.
func printInstruction(s *store.Store, id string) error {
	art, _ := s.Artifact(id)
	if art.Kind != domain.KindInstruction {
		return nil
	}
	content, err := s.Content(art)
	if err != nil {
		return err
	}
	for _, raw := range content.Files {
		say("  %s will tell your agents:\n", id)
		printText("    ", string(raw))
	}
	return nil
}

// printTaken lists the settings an item in the store has.
func printTaken(s *store.Store, art domain.Artifact) error {
	content, err := s.Content(art)
	if err != nil {
		return err
	}
	docs, err := settings.Parse(content.Files)
	if err != nil {
		return err
	}
	return printSettingRows("  ", settings.List(docs), "")
}

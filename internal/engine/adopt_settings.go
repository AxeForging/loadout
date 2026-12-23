package engine

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/store"
)

// OwnSettings are the settings in an agent's own file.
type OwnSettings struct {
	Agent domain.AgentID `json:"agent"`
	File  string         `json:"file"`
	// Sum stands for the file as it was read.
	Sum string `json:"sum"`
	// Settings are what it sets; Taken marks the ones an item in the store has.
	Settings []settings.Setting `json:"settings"`

	doc map[string]any
}

// SettingsAdoption puts settings a person picked from an agent's own file
// into an item of the store. The agent's file stays as it is.
type SettingsAdoption struct {
	Own    *OwnSettings
	Item   string
	New    bool // the store has no such item yet
	Chosen []settings.Setting
	// Replaces are the ones the item has now with another value.
	Replaces []settings.Setting

	art           domain.Artifact
	before, after domain.Content
}

// OwnSettings reads an agent's own settings file. One that can't be read is
// an error that names it.
func (e *Engine) OwnSettings(ctx context.Context, agent domain.AgentID) (*OwnSettings, error) {
	if ad, ok := e.Registry.Get(agent); ok && !ad.Supports(domain.KindSettings) {
		return nil, fmt.Errorf("loadout can't take settings from %s yet", agent)
	}
	ad, det, err := e.installedAgent(ctx, agent, domain.KindSettings)
	if err != nil {
		return nil, err
	}
	// Where the agent keeps them is where it would get them.
	targets, err := ad.Render(domain.Artifact{ID: "own", Kind: domain.KindSettings},
		domain.Content{Files: map[string][]byte{settings.FileFor(string(agent)): []byte("a: 1\n")}})
	if err != nil || len(targets) != 1 {
		return nil, fmt.Errorf("loadout can't take settings from %s yet", agent)
	}
	own := &OwnSettings{Agent: agent}
	if own.File, err = e.targetPath(targets[0], det.Home); err != nil {
		return nil, err
	}
	raw, err := readFile(own.File, "")
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if own.doc, err = settings.ParseJSON(raw); err != nil {
		return nil, fmt.Errorf("%s has a syntax error, so loadout leaves it alone: %w", own.File, err)
	}
	own.Sum = store.Hash(domain.Content{Files: map[string][]byte{"": raw}})
	own.Settings = settings.List(settings.Docs{string(agent): own.doc})
	inStore := map[string]bool{}
	for _, a := range e.Store.Manifest.Artifacts {
		if a.Kind != domain.KindSettings {
			continue
		}
		content, err := e.Store.Content(a)
		if err != nil {
			continue // 'status' names it
		}
		docs, err := settings.Parse(content.Files)
		if err != nil {
			continue
		}
		for _, s := range settings.List(docs) {
			inStore[s.Key()] = true
		}
	}
	for i, s := range own.Settings {
		own.Settings[i].Taken = inStore[s.Key()]
	}
	return own, nil
}

// PlanAdoptSettings picks settings by name for the item in the store, which
// is made when there is none.
func (e *Engine) PlanAdoptSettings(ctx context.Context, agent domain.AgentID, item string, names []string) (*SettingsAdoption, error) {
	own, err := e.OwnSettings(ctx, agent)
	if err != nil {
		return nil, err
	}
	keys, err := settings.Choose(own.Settings, names)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", own.File, err)
	}
	p := &SettingsAdoption{Own: own, Item: item, before: domain.Content{Files: map[string][]byte{}}}
	art, exists := e.Store.Artifact(item)
	switch {
	case !exists:
		if err := store.ValidateName(item); err != nil {
			return nil, err
		}
		p.New = true
	case art.Kind != domain.KindSettings:
		return nil, fmt.Errorf("%q is a %s: pick another item (--as)", item, art.Kind)
	case strings.HasPrefix(art.Origin, domain.OriginSource("")):
		return nil, fmt.Errorf("%q comes from a repo you follow (%s), and an update would find it edited: pick another item (--as)", item, art.Origin)
	default:
		if p.before, err = e.Store.Content(art); err != nil {
			return nil, err
		}
	}
	have, err := settings.Parse(p.before.Files)
	if err != nil {
		return nil, fmt.Errorf("%q: %w", item, err)
	}
	picked, err := settings.Keep(settings.Docs{string(agent): own.doc}, keys)
	if err != nil {
		return nil, err
	}
	more, err := settings.Parse(picked)
	if err != nil {
		return nil, err
	}
	for _, old := range settings.List(have) {
		for _, s := range settings.List(more) {
			if s.Key() == old.Key() && !settings.Same(have, more, s) {
				p.Replaces = append(p.Replaces, old)
			}
		}
	}
	merged, err := settings.Write(settings.Merge(have, more))
	if err != nil {
		return nil, err
	}
	p.art, p.after = art, domain.Content{Files: map[string][]byte{}}
	for name, raw := range p.before.Files {
		p.after.Files[name] = raw
	}
	name := settings.FileFor(string(agent)) // the other agents' files stay as they are
	p.after.Files[name] = merged[name]
	for _, s := range own.Settings {
		if slices.Contains(keys, s.Key()) {
			p.Chosen = append(p.Chosen, s)
		}
	}
	return p, nil
}

// ApplyAdoptSettings writes the item after a yes. The values are the ones the
// agent has, so nothing is left to install: removing the item later leaves the
// person's own.
func (e *Engine) ApplyAdoptSettings(ctx context.Context, p *SettingsAdoption, confirm func(*SettingsAdoption) bool) error {
	if confirm == nil || !confirm(p) {
		return ErrNotConfirmed
	}
	err := e.Store.Change(func() error {
		if p.New {
			if _, err := e.Store.CreateSettings(p.Item, p.after.Files, "local", ""); err != nil {
				return err
			}
		} else {
			now, err := e.Store.Content(p.art)
			if err != nil {
				return err
			}
			if store.Hash(now) != store.Hash(p.before) {
				return fmt.Errorf("%q changed meanwhile: nothing was written, run it again", p.Item)
			}
			if e.BackupDir != "" {
				if _, err := SnapshotStorePaths(e.BackupDir, "adopt", e.Store.Root, []string{p.art.Path}, e.KeepBackups, e.now()); err != nil {
					return fmt.Errorf("snapshot before adopt: %w", err)
				}
			}
			if err := e.Store.ReplaceContent(p.art, p.after.Files); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	// An item with more in it than the agent has is for the next sync.
	if err := e.recordInstalled(ctx, p.Item, p.Own.Agent); err != nil && !errors.Is(err, errNotInstalled) {
		return err
	}
	return nil
}

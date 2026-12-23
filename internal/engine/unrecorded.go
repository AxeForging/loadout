package engine

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// An artifact can be in an agent without a record: an older version was ended
// before it wrote one, or 'loadout restore' brought the files back.

// unrecorded reports whether the item is in place and has no record.
func (it Item) unrecorded() bool {
	return it.StateHash == "" && it.Op == OpNoop && (it.Merge != adapter.MergeJSON || len(it.keys) > 0)
}

// recordPresent makes those records, for what is all there.
func (e *Engine) recordPresent(p *Plan) error {
	present := &Plan{}
	for _, it := range p.Items {
		if !it.unrecorded() || slices.ContainsFunc(p.Items, func(o Item) bool { return o.place() == it.place() && o.Op != OpNoop }) {
			continue
		}
		if at := it.place(); !slices.ContainsFunc(present.Items, func(o Item) bool { return o.place() == at }) {
			for _, o := range p.Items {
				if o.place() == at {
					present.Items = append(present.Items, o)
				}
			}
		}
	}
	if len(present.Items) == 0 {
		return nil
	}
	return e.recordItems(present)
}

// recordItems makes the records of a plan whose items are all in place.
func (e *Engine) recordItems(p *Plan) error {
	return e.alone(func() error {
		if err := e.rememberReplaced(p); err != nil {
			return err
		}
		return e.changeState(func(st *state) { st.recordInstalled(p.Items) })
	})
}

// findUnrecorded finds such parts of an artifact. What has loadout's mark on it (a
// block, a hook's script and entry) is returned like a record. Anything else can
// be the person's own: it is only named. startedIn is a file with an entry that
// stays, and that starts the hook's script.
func (e *Engine) findUnrecorded(rp *RemovalPlan, ad adapter.Adapter, home string, art domain.Artifact, content domain.Content, records map[string]string, force bool) (found map[string]string, startedIn string) {
	targets, err := ad.Render(art, content)
	if err != nil {
		return nil, ""
	}
	found = map[string]string{}
	warn := func(place, reason string) {
		same := func(w RemovalWarning) bool { return w.Artifact == art.ID && w.Agent == ad.ID() && w.RelPath == place }
		if !slices.ContainsFunc(rp.Warnings, same) {
			rp.Warnings = append(rp.Warnings, RemovalWarning{Artifact: art.ID, Agent: ad.ID(), RelPath: place, Reason: reason})
		}
	}
	for _, tf := range targets {
		key := e.stateKey(tf.Root, tf.RelPath)
		abs, err := e.targetPath(tf, home)
		if _, known := records[key]; known || err != nil || tf.Root == adapter.RootProject && e.ProjectRoot == "" {
			continue
		}
		raw, err := readFile(abs, projectOf(tf.Root, abs, tf.RelPath))
		if err != nil {
			continue
		}
		switch {
		case tf.Merge == adapter.MergeBlock:
			if adapter.ExtractBlock(raw, art.ID) != nil {
				found[key] = fragmentHash(tf.Merge, tf.Content)
			}
		case art.Kind == domain.KindHook && tf.Merge == adapter.MergeReplace:
			found[key] = store.HashBytes(tf.Content)
		case art.Kind == domain.KindHook:
			entries, stores, all := ourEntries(ad, art, content, raw)
			switch {
			case entries == nil && all:
			case all && (stores || force):
				found[key] = keysRecord(tf.Content, map[string]any{"hooks": entries})
			case !all:
				startedIn = abs
				warn(tf.RelPath, "a command of yours is in the same entry as the hook's, and loadout has no record of it — left in place. Take the hook's command out yourself")
			default:
				startedIn = abs
				warn(tf.RelPath, "loadout has no record of the hook's entry there, and it isn't the store's version — left in place (re-run with --force to remove; a snapshot is taken first)")
			}
		default:
			if then, err := merged(tf.Merge, raw, tf.Content); err != nil || string(then) != string(raw) {
				continue
			}
			place := tf.RelPath
			if art.Kind == domain.KindSkill {
				place = "skills/" + art.ID
			}
			warn(place, "the same is there, but loadout has no record of putting it there, so it stays. If you don't want it, delete it yourself")
		}
	}
	return found, startedIn
}

// ourEntries are the entries in an agent's file that start a hook's script, as
// a record has them. stores: they are what the store has now. all is false
// when a command of the person's is in one of them.
func ourEntries(ad adapter.Adapter, art domain.Artifact, content domain.Content, raw []byte) (entries map[string]any, stores, all bool) {
	doc, _ := parseObject(raw)
	events, _ := doc["hooks"].(map[string]any)
	stores, all = true, true
	for _, event := range sortedKeys(events) {
		groups, _ := events[event].([]any)
		var hashes []any
		for _, g := range groups {
			one, _ := json.Marshal(map[string]any{"hooks": map[string]any{event: []any{g}}})
			ours := ""
			commands := hookCommands(one)
			for _, h := range commands {
				if startsScript(h.command, art.ID) {
					ours = h.command
				}
			}
			if ours == "" {
				continue
			}
			all = all && len(commands) == 1
			hashes = append(hashes, hashValue(g))
			files, err := adapter.HookFiles(ad, art, content, ours)
			if err != nil {
				stores = false
				continue
			}
			want, _ := parseObject(files[len(files)-1].Content)
			is, _ := parseObject(one)
			stores = stores && reflect.DeepEqual(want, is)
		}
		if hashes != nil {
			if entries == nil {
				entries = map[string]any{}
			}
			entries[event] = hashes
		}
	}
	return entries, stores, all
}

// startsScript reports whether a command is one that loadout writes for a hook.
func startsScript(command, hook string) bool {
	return strings.HasSuffix(strings.Trim(command, "'"), "/"+adapter.HookScript(hook))
}

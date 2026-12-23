package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// fits notes what an agent can't do of a hook, and reports whether it gets one.
func (p *Plan) fits(agent domain.AgentID, art domain.Artifact, content domain.Content, st state, shared readHook) bool {
	spec, err := domain.ParseHookSpec(content.Files["hook.yaml"])
	if err != nil {
		return true // rendering it says what is wrong
	}
	why, runs := adapter.HookGap(agent, spec)
	if why == "" {
		return true
	}
	if !runs && shared.command != "" {
		why += ". " + shared.anyway()
	}
	p.NotApplicable = append(p.NotApplicable, NotApplicable{
		Agent: agent, Artifact: art.ID, Reason: why, Partly: runs,
		Active: !runs && len(st.Artifacts[art.ID][st.group(agent)]) > 0,
	})
	return runs
}

// readHook is a hook as an agent finds it in the usual folder of another one
// whose hooks it runs as well (see adapter.HookAgent.Reads).
type readHook struct {
	agent          domain.AgentID // the one that reads it
	command, event string
	path           string
	willBe         []byte // its script after this run
}

// isStores reports whether that is what the store has now. Only then does an
// agent share it: what starts there has to be what the question shows.
func (r readHook) isStores(content domain.Content) bool {
	spec, err := domain.ParseHookSpec(content.Files["hook.yaml"])
	if err != nil || r.command == "" {
		return false
	}
	other := adapter.HookAgents[adapter.HookAgents[r.agent].Reads]
	return r.willBe != nil && bytes.Equal(r.willBe, content.Files[spec.Script]) && r.event == other.Events[spec.Event]
}

func (r readHook) anyway() string {
	from := adapter.HookAgents[r.agent].Reads
	return fmt.Sprintf("But %s also reads %s's hooks in %s, so it may run there all the same", displayNames[r.agent], displayNames[from], adapter.HookAgents[from].Home+"/"+adapter.HookAgents[from].File)
}

var displayNames = map[domain.AgentID]string{domain.AgentCursor: "Cursor", domain.AgentClaudeCode: "Claude Code"}

// readHook looks a hook up in the folder that agent reads as well, the way it
// is after this run. That is the other agent's usual folder, also while a
// variable names another one.
func (e *Engine) readHook(agent domain.AgentID, art domain.Artifact, pending map[string][]byte) readHook {
	other, reads := adapter.HookAgents[adapter.HookAgents[agent].Reads]
	home, err := os.UserHomeDir()
	if !reads || err != nil || art.Kind != domain.KindHook {
		return readHook{}
	}
	place := func(rel string) string {
		return filepath.Join(home, strings.TrimPrefix(other.Home, "~/"), filepath.FromSlash(rel))
	}
	at := func(rel string) []byte {
		abs := place(rel)
		raw, planned := pending[abs]
		if !planned {
			raw, _ = os.ReadFile(abs)
		}
		return raw
	}
	script := adapter.HookScript(art.ID)
	for _, h := range hookCommands(at(other.File)) {
		if startsScript(h.command, art.ID) {
			return readHook{agent: agent, command: h.command, event: h.event, path: place(script), willBe: at(script)}
		}
	}
	return readHook{}
}

type hookCommand struct{ event, command string }

// hookCommands lists what a file with hooks starts, in either shape.
func hookCommands(raw []byte) []hookCommand {
	doc, _ := parseObject(raw)
	events, _ := doc["hooks"].(map[string]any)
	var out []hookCommand
	for _, event := range sortedKeys(events) {
		groups, _ := events[event].([]any)
		for _, g := range groups {
			group, _ := g.(map[string]any)
			list, nested := group["hooks"].([]any)
			if !nested {
				list = []any{group}
			}
			for _, h := range list {
				entry, _ := h.(map[string]any)
				if c, ok := entry["command"].(string); ok {
					out = append(out, hookCommand{event, c})
				}
			}
		}
	}
	return out
}

// runsAnyway notes a hook that isn't meant for an agent which runs it even so:
// it reads it from another one's folder, or still has a copy from before.
func (p *Plan) runsAnyway(agent domain.AgentID, art domain.Artifact, st state, r readHook) {
	if art.Kind != domain.KindHook {
		return
	}
	why, active := "it isn't meant for it", len(st.Artifacts[art.ID][st.group(agent)]) > 0
	if r.command != "" {
		why += ". " + r.anyway()
	}
	if active || r.command != "" {
		p.NotApplicable = append(p.NotApplicable, NotApplicable{Agent: agent, Artifact: art.ID, NotMeant: true, Active: active, Reason: why})
	}
}

// sharesHook notes that an agent starts another one's copy of a hook.
func (p *Plan) sharesHook(agent domain.AgentID, art domain.Artifact) {
	if p.alsoIn == nil {
		p.alsoIn = map[string][]domain.AgentID{}
	}
	p.alsoIn[art.ID] = append(p.alsoIn[art.ID], agent)
}

// startsVersion is the script that an entry was planned for.
type startsVersion struct{ path, hash string }

// entriesFollow ties a hook's entry to its script. While a script of the
// person's own stands there, the entry stays as it is as well: it would start
// something else than the question shows.
func entriesFollow(items []Item, shared readHook, f Filter, pending map[string][]byte) {
	for i, it := range items {
		if it.Artifact.Kind != domain.KindHook || it.Merge != adapter.MergeJSON {
			continue
		}
		if shared.command != "" {
			items[i].starts = startsVersion{shared.path, store.HashBytes(shared.willBe)}
			continue
		}
		script := items[0]
		items[i].starts = startsVersion{script.AbsPath, store.HashBytes(script.Fragment)}
		if f.Force || !script.blocked() || it.Op == OpNoop || it.blocked() {
			continue
		}
		items[i].Follows, items[i].LocalEdit, items[i].Conflict = true, it.StateHash != "", it.StateHash == ""
		items[i].kept, _ = recordedKeys(it.StateHash, it.rendered)
		items[i].Notes = append(it.Notes, "not changed either: it starts your version of the script")
		pending[it.AbsPath] = it.Current
	}
}

// withScripts holds back the entries whose script isn't, or won't be, the one
// they were planned for.
func withScripts(ready []Item, held []Held) ([]Item, []Held) {
	var out []Item
	for _, it := range ready {
		if it.starts.path == "" || slices.ContainsFunc(ready, func(o Item) bool { return o.AbsPath == it.starts.path }) {
			out = append(out, it)
			continue
		}
		raw, err := readFile(it.starts.path, "")
		if err != nil || store.HashBytes(raw) != it.starts.hash {
			held = append(held, Held{Item: it, Reason: fmt.Sprintf("the script it starts, %s, %s", it.starts.path, heldChanged)})
			continue
		}
		out = append(out, it)
	}
	return out, held
}

// withNeeds adds what an agent's file with hooks can't be without.
func (it Item) withNeeds(doc []byte) ([]byte, error) {
	needs := adapter.HookAgents[it.Agent].Needs
	if it.Artifact.Kind != domain.KindHook || it.Merge != adapter.MergeJSON || len(needs) == 0 {
		return doc, nil
	}
	have, err := parseObject(doc)
	if err != nil {
		return nil, err
	}
	missing := maps.Clone(needs)
	maps.DeleteFunc(missing, func(k string, _ any) bool { _, there := have[k]; return there })
	if len(missing) == 0 {
		return doc, nil
	}
	fragment, err := json.Marshal(missing)
	if err != nil {
		return nil, err
	}
	return jsonMerge(doc, fragment)
}

// keepOwnScript goes on recording an agent's own copy of a hook's script while
// its entry starts another agent's, so that rm still takes the copy out.
func keepOwnScript(before, now map[string]string, artifact string, agent domain.AgentID) {
	script := adapter.HookScript(artifact)
	if hash, had := before[script]; had && now[script] == "" && adapter.HookAgents[agent].Reads != "" {
		now[script] = hash
	}
}

// startsScriptOf says whose copies of a hook's script an agent's file starts.
func startsScriptOf(agent domain.AgentID, hook string, raw []byte) []domain.AgentID {
	row, script := adapter.HookAgents[agent], "/"+adapter.HookScript(hook)
	var out []domain.AgentID
	for _, h := range hookCommands(raw) {
		switch {
		case !strings.Contains(h.command, script):
		case row.Reads != "" && strings.Contains(h.command, adapter.HookAgents[row.Reads].Home+script):
			out = append(out, row.Reads)
		default:
			out = append(out, agent)
		}
	}
	return out
}

// startedElsewhere finds files that still start another agent's copy and that
// this removal doesn't change, such as one with comments: loadout can't read
// that, and Cursor can.
func (e *Engine) startedElsewhere(rp *RemovalPlan, startedIn map[StateKey]string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	for _, it := range rp.Items {
		if it.Op != OpDelete || it.Artifact.Kind != domain.KindHook {
			continue
		}
		for _, row := range adapter.HookAgents {
			file := filepath.Join(home, strings.TrimPrefix(row.Home, "~/"), row.File)
			if row.Reads != it.Agent || slices.ContainsFunc(rp.Items, func(o Item) bool { return o.AbsPath == file && o.Artifact.ID == it.Artifact.ID }) {
				continue
			}
			command := adapter.HookAgents[row.Reads].Home + "/" + adapter.HookScript(it.Artifact.ID)
			if raw, _ := os.ReadFile(file); bytes.Contains(raw, []byte(command)) {
				startedIn[StateKey{Artifact: it.Artifact.ID, Agent: it.Agent}] = file
			}
		}
	}
}

// NotForDoc is something of the store an agent doesn't get, or not all of it.
type NotForDoc struct {
	Artifact string `json:"artifact"`
	Agent    string `json:"agent"`
	Reason   string `json:"reason"`
	Partly   bool   `json:"partly"`
	// Active: a copy installed before is still there and runs.
	Active bool `json:"active"`
}

// NotForDocs lists what the agents don't get, where there is a reason to say.
func (p *Plan) NotForDocs() []NotForDoc {
	out := []NotForDoc{}
	for _, na := range p.NotApplicable {
		if na.Reason != "" {
			out = append(out, NotForDoc{Artifact: na.Artifact, Agent: string(na.Agent), Reason: na.Reason, Partly: na.Partly, Active: na.Active})
		}
	}
	return out
}

// NotFor words NotForDocs, one line per agent and reason. With an artifact it
// is only about that.
func (p *Plan) NotFor(artifact string) []string {
	type group struct{ how, agent, reason string }
	var order []group
	names := map[group][]string{}
	for _, n := range p.NotForDocs() {
		if artifact != "" && n.Artifact != artifact {
			continue
		}
		g := group{"not for", n.Agent, n.Reason}
		if n.Partly {
			g.how = "only partly for"
		}
		if names[g] == nil {
			order = append(order, g)
		}
		names[g] = append(names[g], n.Artifact)
	}
	var out []string
	for _, g := range order {
		out = append(out, fmt.Sprintf("%s %s: hook %s — %s", g.how, g.agent, strings.Join(names[g], ", "), g.reason))
	}
	return out
}

// entriesFirst orders removals so that a run that stops halfway never leaves
// an entry whose script is gone: Gemini CLI then blocks every tool.
func entriesFirst(items []Item) []Item {
	deletes := func(it Item) bool { return it.Op == OpDelete }
	files := slices.DeleteFunc(slices.Clone(items), func(it Item) bool { return !deletes(it) })
	return append(slices.DeleteFunc(slices.Clone(items), deletes), files...)
}

// scriptsFirst is the same for what a snapshot puts back.
func scriptsFirst(entries []SnapshotEntry) []SnapshotEntry {
	shared := slices.DeleteFunc(slices.Clone(entries), func(en SnapshotEntry) bool { return !en.sharedJSON() })
	return append(slices.DeleteFunc(slices.Clone(entries), SnapshotEntry.sharedJSON), shared...)
}

// keepStartedScripts leaves a hook's script where an entry that the person
// changed still starts it. startedIn names the files with such an entry.
func (rp *RemovalPlan) keepStartedScripts(startedIn map[StateKey]string) {
	rp.Items = slices.DeleteFunc(rp.Items, func(it Item) bool {
		file := startedIn[StateKey{Artifact: it.Artifact.ID, Agent: it.Agent}]
		if it.Op != OpDelete || file == "" {
			return false
		}
		rp.Warnings = append(rp.Warnings, RemovalWarning{
			Artifact: it.Artifact.ID, Agent: it.Agent, RelPath: it.RelPath,
			Reason: fmt.Sprintf("an entry in %s still starts it — left on disk. Take that entry out yourself, then delete this file", file),
		})
		rp.retain(it)
		return true
	})
}

// replaceHooks puts a hook that changed where its old version is, because
// Codex ties its trust to the place of each: the ones after it stay trusted.
func replaceHooks(doc, fragment []byte, gone map[string]any, back befores) ([]byte, error) {
	var want struct{ Hooks map[string][]any }
	old, _ := gone["hooks"].(map[string]any)
	if len(old) == 0 || json.Unmarshal(fragment, &want) != nil {
		return doc, nil
	}
	disk, err := parseObject(doc)
	if err != nil {
		return nil, err
	}
	events, _ := disk["hooks"].(map[string]any)
	for _, event := range sortedKeys(want.Hooks) {
		at := []string{"hooks", event}
		goes, _ := old[event].([]any)
		list, _ := events[event].([]any)
		var had []string
		if b := back.at(at); b != nil {
			had = b.Items
		}
		for _, v := range want.Hooks[event] {
			i := slices.IndexFunc(list, func(x any) bool {
				h := hashValue(x)
				return containsDeep(goes, h) && !slices.Contains(had, h)
			})
			if i < 0 || containsDeep(list, v) {
				continue
			}
			if doc, err = setItem(doc, at, i, v); err != nil {
				return nil, err
			}
			list[i] = v
		}
	}
	return doc, nil
}

// Todo is what the person still has to do in an agent after a change.
type Todo struct {
	Agent string `json:"agent"`
	Text  string `json:"text"`
}

// Todos follow from what an apply wrote.
func (p *Plan) Todos() []Todo { return todos(p.Changes(), Item.merge) }

// Todos follow from what an uninstall took out.
func (rp *RemovalPlan) Todos() []Todo {
	return todos(rp.Items, func(it Item, from []byte) ([]byte, error) {
		left, _, err := it.takeOut(from)
		return left, err
	})
}

// todos compares each file before all the steps with how it is after them:
// something that only moved in between is where it was.
func todos(items []Item, step func(Item, []byte) ([]byte, error)) []Todo {
	type file struct {
		agent         domain.AgentID
		path          string
		before, after []byte
	}
	var files []file
	for _, it := range items {
		if it.held || it.Merge != adapter.MergeJSON {
			continue
		}
		i := slices.IndexFunc(files, func(f file) bool { return f.path == it.AbsPath })
		if i < 0 {
			i = len(files)
			files = append(files, file{it.Agent, it.AbsPath, it.Current, it.Current})
		}
		if after, err := step(it, files[i].after); err == nil {
			files[i].after = after
		}
	}
	var out []Todo
	for _, f := range files {
		out = addTodo(out, f.agent, f.before, f.after)
	}
	return out
}

func addTodo(to []Todo, agent domain.AgentID, before, after []byte) []Todo {
	row := adapter.HookAgents[agent]
	add := func(text string, holds func(before, after []byte) bool) {
		if todo := (Todo{Agent: string(agent), Text: text}); text != "" && !slices.Contains(to, todo) && holds(before, after) {
			to = append(to, todo)
		}
	}
	add(row.Trust, newPlaces)
	add(row.Untried, firstHook)
	return to
}

// firstHook reports whether a file starts a hook of loadout's and didn't before.
func firstHook(before, after []byte) bool {
	ours := func(h hookCommand) bool { return strings.Contains(h.command, "/hooks/loadout-") }
	return !slices.ContainsFunc(hookCommands(before), ours) && slices.ContainsFunc(hookCommands(after), ours)
}

// newPlaces reports whether a hook is where it, as it is, wasn't before.
func newPlaces(before, after []byte) bool {
	events := func(raw []byte) map[string]any {
		doc, _ := parseObject(raw)
		hooks, _ := doc["hooks"].(map[string]any)
		return hooks
	}
	was := events(before)
	for event, v := range events(after) {
		list, _ := v.([]any)
		old, _ := was[event].([]any)
		for i := range list {
			if i >= len(old) || !reflect.DeepEqual(old[i], list[i]) {
				return true
			}
		}
	}
	return false
}

// readBefore is a file as it is now, for comparing later; nothing if it can't
// be read.
func readBefore(en SnapshotEntry) []byte {
	raw, _ := readFile(en.AbsPath, en.project())
	return raw
}

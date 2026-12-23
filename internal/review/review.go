// Package review says what a change lets run or allows, so a person sees it
// before answering a question: hook scripts, MCP servers, settings that start
// something or loosen permissions, executable files, and skills or commands
// that run commands themselves. It reads content and decides nothing.
//
// Values of secrets are never part of it, and every text is one line without
// control characters.
package review

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"path"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
)

// What a notice is about.
const (
	Runs    = "runs"    // something gets started
	Allows  = "allows"  // permissions get looser
	Removes = "removes" // something that protects goes away
	Sets    = "sets"    // other settings, by name, so nothing is left unsaid

	// Unknown is a setting loadout has no idea about. It counts as running.
	Unknown = "unknown"

	protects = "protects" // no notice: only when it goes away, see NotIn
)

// Notice is one line of the review.
type Notice struct {
	Artifact string   `json:"artifact"`
	Kind     string   `json:"kind"`
	Agents   []string `json:"agents,omitempty"`
	Does     string   `json:"does"`
	What     string   `json:"what"`
	// OnlyIfReplaced: it applies only when the person also chooses to replace
	// a file or an item of their own.
	OnlyIfReplaced bool `json:"onlyIfReplaced,omitempty"`
	// Files are those it is about that get run, with their text.
	Files []File `json:"files,omitempty"`
}

// Fact is one thing content does. sum tells two versions of it apart when the
// text can't (a script's content, a masked value). open: a secret may be
// readable in it.
type Fact struct {
	does, label, item, sum string
	open                   bool
	file, text             string // the file that gets run
}

const hookLabel = "hook: "

type Facts []Fact

// NotIn returns the facts that are new or changed compared with before, and
// the protection that was there before and isn't now.
func (f Facts) NotIn(before Facts) Facts {
	had := map[Fact]bool{}
	for _, b := range before {
		had[b] = true
	}
	var out Facts
	for _, x := range f {
		if !had[x] {
			had[x] = true // each once
			out = append(out, x)
		}
	}
	has := map[Fact]bool{}
	for _, x := range f {
		has[x] = true
	}
	for _, b := range before {
		if b.does == protects && !has[b] {
			has[b] = true
			b.does, b.label = Removes, "protection that goes away: "+b.label
			out = append(out, b)
		}
	}
	return out
}

// Lost returns the protection in before that f doesn't have.
func (f Facts) Lost(before Facts) Facts {
	var out Facts
	for _, x := range f.NotIn(before) {
		if x.does == Removes {
			out = append(out, x)
		}
	}
	return out
}

// Without drops the facts of one kind.
func (f Facts) Without(does string) Facts {
	var out Facts
	for _, x := range f {
		if x.does != does {
			out = append(out, x)
		}
	}
	return out
}

// Sum is one hash for all the facts, whatever their order.
func (f Facts) Sum() string {
	lines := make([]string, len(f))
	for i, x := range f {
		lines[i] = fmt.Sprintf("%q %q %q %q", x.does, x.label, x.item, x.sum)
	}
	sort.Strings(lines)
	return hash([]byte(strings.Join(lines, "\n")))
}

// Asking are the facts that need a yes of their own.
func (f Facts) Asking() Facts { return f.Without(Sets).Without(protects) }

// Notices groups facts with the same label into one line each.
func (f Facts) Notices(artifact, kind string) []Notice {
	type group struct{ does, label string }
	items, files := map[group][]string{}, map[group][]File{}
	var order []group
	for _, does := range []string{Runs, Allows, Removes, Unknown, Sets} {
		for _, x := range f {
			if x.does != does {
				continue
			}
			g := group{does, x.label}
			if _, ok := items[g]; !ok {
				order = append(order, g)
			}
			items[g] = append(items[g], x.item)
			if x.file != "" {
				files[g] = append(files[g], fileOf(x.file, x.text))
			}
		}
	}
	out := make([]Notice, 0, len(order))
	for _, g := range order {
		out = append(out, Notice{Artifact: safetext.Line(artifact), Kind: kind, Does: g.does, What: safetext.Line(g.label + strings.Join(items[g], ", ")), Files: files[g]})
	}
	return out
}

// Of compares two versions of an artifact as the store holds it; before is
// empty for a new one. The files of now can be read in the folder at, if any.
func Of(a domain.Artifact, now, before domain.Content, at string) []Notice {
	return At(Artifact(a.Kind, now.Files).NotIn(Artifact(a.Kind, before.Files)).Notices(a.ID, string(a.Kind)), at)
}

// Artifact reads an artifact's files as the store holds them.
func Artifact(kind domain.ArtifactKind, files map[string][]byte) Facts {
	var out Facts
	for _, name := range sortedKeys(files) {
		raw := files[name]
		switch kind {
		case domain.KindHook:
			if name == "hook.yaml" {
				out = append(out, hookSpec(raw, files))
			}
		case domain.KindMCP:
			if name == "mcp.yaml" {
				var server map[string]any
				if err := domain.UnmarshalYAML(raw, &server); err != nil {
					out = append(out, unreadable(name, raw))
					continue
				}
				out = append(out, mcpServer("", server))
			}
		case domain.KindSettings:
			var doc map[string]any
			if err := domain.UnmarshalYAML(raw, &doc); err != nil {
				out = append(out, unreadable(name, raw))
				continue
			}
			agent := strings.TrimSuffix(name, ".yaml") + ": "
			for _, f := range document(doc) {
				f.label = agent + f.label
				out = append(out, f)
			}
		case domain.KindCommand:
			out = append(out, Markdown(raw)...)
		case domain.KindSkill:
			out = append(out, SkillFile(name, raw)...)
		}
	}
	return out
}

// SkillFile reads one file of a skill; name is relative to the skill's folder.
func SkillFile(name string, raw []byte) Facts {
	base := path.Base(name)
	switch {
	case strings.EqualFold(base, "SKILL.md"): // Codex also finds one further down
		return Markdown(raw)
	case strings.EqualFold(path.Join(path.Base(path.Dir(name)), base), "agents/openai.yaml"):
		return codexExtras(name, raw)
	case loadedByItself(name):
		return Facts{{does: Runs, label: "files an agent may load by itself, look at them: ", item: name, sum: hash(raw), file: name, text: string(raw)}}
	case executable(name, raw):
		return Facts{{does: Runs, label: "files that can run: ", item: name, sum: hash(raw), file: name, text: string(raw)}}
	}
	return nil
}

// codexExtras reads the file in which a skill tells Codex how to show it and
// which MCP servers to get for it.
func codexExtras(name string, raw []byte) Facts {
	var doc map[string]any
	if err := domain.UnmarshalYAML(raw, &doc); err != nil {
		return Facts{unreadable(name, raw)}
	}
	delete(doc, "interface") // names, icons, colours
	delete(doc, "policy")    // whether Codex may pick the skill itself
	var out Facts
	for _, key := range sortedKeys(doc) {
		text, open := compact("", doc[key])
		out = append(out, Fact{does: Runs, label: "Codex sets up for it: ", item: key + " " + text, sum: hash(encode(doc[key])), open: open})
	}
	return out
}

var (
	// agentFolderRe: folders in which agents keep plugins, hooks, servers and
	// settings.
	agentFolderRe = regexp.MustCompile(`(?i)^\.(claude|codex|cursor|gemini|agents?|agy|antigravity|plugin)\b`)
	agentFiles    = map[string]bool{
		".mcp.json": true, ".lsp.json": true, ".app.json": true, "plugin.json": true, "plugins.json": true, "gemini-extension.json": true,
		"hooks/hooks.json": true, "monitors/monitors.json": true,
	}
)

// loadedByItself reports whether an agent could act on a file just because it
// is in a folder of this shape, without anyone using the skill.
func loadedByItself(name string) bool {
	parts := strings.Split(strings.ToLower(name), "/")
	for _, p := range parts {
		if agentFolderRe.MatchString(p) {
			return true
		}
	}
	last := parts[len(parts)-1]
	return agentFiles[last] || len(parts) > 1 && agentFiles[parts[len(parts)-2]+"/"+last]
}

var (
	blockNameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	// plainWordRe is a name that every shell takes as one plain word, and nameRe one
	// that is fine for a file.
	plainWordRe = regexp.MustCompile(`^[\p{L}\p{M}\p{N}._+@-]+$`)
	nameRe      = regexp.MustCompile(`^[\p{L}\p{M}\p{N}._+@ -]+$`)
	noWords     = regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	ownMarkRe   = regexp.MustCompile(`<!--\s*loadout:(begin|end)[^\n>]*>?`)
)

// CheckName refuses a name that could do harm where it ends up: in a path, a
// command or the mark around an instruction.
func CheckName(a domain.Artifact) error {
	fine, may := nameRe, "letters, digits, spaces and . _ + @ -"
	switch a.Kind {
	case domain.KindHook: // part of a command
		fine, may = plainWordRe, "letters, digits and . _ + @ -"
	case domain.KindInstruction:
		fine, may = blockNameRe, "the letters a to z, digits and . _ -"
	}
	if fine.MatchString(a.ID) {
		return nil
	}
	better := strings.Trim(noWords.ReplaceAllString(a.ID, "-"), "-.")
	if better == "" {
		better = "my-" + string(a.Kind)
	}
	return fmt.Errorf("%s %q can't have this name: only %s are safe there — rename it in loadout.yaml, for example to id: %s", a.Kind, a.ID, may, better)
}

// Check refuses content that must not get into the store or an agent whatever
// a person answers: they would agree to something else than they see.
func Check(a domain.Artifact, c domain.Content) error {
	if err := CheckName(a); err != nil {
		return err
	}
	spelled := map[string]string{}
	for _, name := range sortedKeys(c.Files) {
		if other, taken := spelled[strings.ToLower(name)]; taken {
			return fmt.Errorf("%s %q has %s and %s: on many systems they are one file, and nobody can say which — rename one", a.Kind, a.ID, other, name)
		}
		spelled[strings.ToLower(name)] = name
	}
	switch a.Kind {
	case domain.KindInstruction:
		for _, raw := range c.Files {
			if m := ownMarkRe.Find(raw); m != nil {
				return fmt.Errorf("instruction %q has loadout's own mark %q in its text, so loadout couldn't tell where it ends — take that line out", a.ID, m)
			}
		}
	case domain.KindSkill:
		tops := []string{""} // where agents look: the folder itself, and any with a SKILL.md
		for name := range c.Files {
			if dir, base := path.Split(name); dir != "" && strings.EqualFold(base, "SKILL.md") {
				tops = append(tops, dir)
			}
		}
		for _, name := range sortedKeys(c.Files) {
			for _, top := range tops {
				inside, ok := strings.CutPrefix(name, top)
				if !ok || !loadedByItself(inside) {
					continue
				}
				if first, _, _ := strings.Cut(inside, "/"); agentFolderRe.MatchString(first) || agentFiles[strings.ToLower(inside)] {
					return fmt.Errorf("skill %q is also a plugin: with %s in it, an agent starts hooks, servers or other things on its own, without anyone using the skill — install it as a plugin in the agent, or take that file out", a.ID, name)
				}
			}
		}
	case domain.KindSettings:
		for _, f := range Artifact(a.Kind, c.Files) {
			if f.open {
				return fmt.Errorf("settings %q hold what looks like a password or token, next to text that runs: %s — put the secret in a variable (${NAME}) outside the store", a.ID, strings.TrimSpace(f.label))
			}
		}
	}
	return nil
}

// plainExt and plainName are files that hold text, data or pictures. Any other
// one counts as something that can run.
var (
	plainExt = map[string]bool{
		".md": true, ".mdx": true, ".txt": true, ".rst": true, ".adoc": true, ".json": true, ".jsonl": true,
		".yaml": true, ".yml": true, ".toml": true, ".xml": true, ".csv": true, ".tsv": true, ".html": true, ".css": true,
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".svg": true, ".ico": true, ".pdf": true,
		".ttf": true, ".otf": true, ".woff": true, ".woff2": true, ".tmpl": true, ".template": true, ".example": true,
	}
	plainName = regexp.MustCompile(`^(licen[sc]e|copying|notice|readme|changelog|authors|version|\.gitignore|\.gitattributes|\.gitkeep)$`)
)

func executable(name string, raw []byte) bool {
	name = strings.ToLower(name)
	if !plainExt[path.Ext(name)] && !plainName.MatchString(path.Base(name)) {
		return true
	}
	for _, folder := range strings.Split(path.Dir(name), "/") {
		if folder == "scripts" || folder == "bin" {
			return true
		}
	}
	for _, magic := range []string{"#!", "\ufeff#!", "\x7fELF", "MZ", "\xcf\xfa\xed\xfe", "\xce\xfa\xed\xfe", "\xfe\xed\xfa", "\xca\xfe\xba\xbe", "\x00asm"} {
		if strings.HasPrefix(string(raw), magic) {
			return true
		}
	}
	return false
}

func hookSpec(raw []byte, files map[string][]byte) Fact {
	spec, err := domain.ParseHookSpec(raw)
	if err != nil {
		return unreadable("hook.yaml", raw)
	}
	return Fact{does: Runs, item: hookLine(spec.Script, spec.Event, spec.Matcher), sum: hash(raw) + hash(files[spec.Script]), file: spec.Script, text: string(files[spec.Script])}
}

func hookLine(command, event, matcher string) string {
	line := command + " on " + event
	if fetchesNewest(strings.Fields(command)) {
		line += " (" + newest + ")"
	}
	if matcher != "" {
		line += ", for " + matcher
	}
	return line
}

// CheckIncoming is Check for what comes from outside: it refuses a private key
// too. It is no use to anyone else, and whoever sent it wants to know.
func CheckIncoming(a domain.Artifact, c domain.Content) error {
	for _, name := range sortedKeys(c.Files) {
		if domain.HasPrivateKey(c.Files[name]) {
			return fmt.Errorf("%s %q has a private key in %s — take it out; if it is a real one, replace it wherever it is used", a.Kind, a.ID, name)
		}
	}
	return Check(a, c)
}

// unreadable: what can't be read can't be judged, and that is said too.
func unreadable(name string, raw []byte) Fact {
	return Fact{does: Runs, item: "can't tell what this does: " + name + " can't be read", sum: hash(raw)}
}

var (
	inlineRe = regexp.MustCompile("!`([^`]+)`")
	fencedRe = regexp.MustCompile("(?s)```!(.*?)```")

	newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u0085", "\n", "\u2028", "\n", "\u2029", "\n")
)

// Markdown reads a skill or command document: what its header asks for and
// the shell commands that run as soon as it is used. Agents differ in what
// they take for a header, so whatever one of them could is read, and what
// can't be read for sure is said.
func Markdown(raw []byte) Facts {
	text := newlines.Replace(string(raw))
	out := header(string(raw))
	for _, re := range []*regexp.Regexp{inlineRe, fencedRe} {
		for _, m := range re.FindAllStringSubmatch(text, -1) {
			if command := strings.TrimSpace(m[1]); command != "" {
				line, _ := running("", command)
				out = append(out, Fact{does: Runs, label: "runs when it is used: ", item: "`" + line + "`", sum: hash([]byte(command))})
			}
		}
	}
	return out
}

// JSON reads a settings or MCP file of an agent, or a part of one. Something
// that is no JSON object holds nothing loadout would merge.
func JSON(raw []byte) Facts {
	var doc map[string]any
	if json.Unmarshal(raw, &doc) != nil {
		return nil
	}
	return document(doc)
}

// kept stands for a value that a change leaves as it is.
type kept struct{}

// Change is what now does that before didn't, for two versions of a settings
// or MCP file. What a person has in a server that loadout also writes to is
// theirs: it is named, not shown.
func Change(now, before []byte) Facts {
	var doc, old map[string]any
	if json.Unmarshal(now, &doc) != nil {
		return nil
	}
	_ = json.Unmarshal(before, &old)
	servers, _ := doc["mcpServers"].(map[string]any)
	oldServers, _ := old["mcpServers"].(map[string]any)
	for name := range servers {
		server, _ := servers[name].(map[string]any)
		was, _ := oldServers[name].(map[string]any)
		if reflect.DeepEqual(server, was) {
			continue
		}
		for _, group := range []string{"env", "headers"} {
			vars, _ := server[group].(map[string]any)
			oldVars, _ := was[group].(map[string]any)
			for v := range vars {
				if o, had := oldVars[v]; had && reflect.DeepEqual(vars[v], o) {
					vars[v] = kept{}
				}
			}
		}
	}
	return document(doc).NotIn(document(old))
}

func document(doc map[string]any) Facts {
	var out Facts
	for _, key := range sortedKeys(doc) {
		if _, number := doc[key].(float64); key == "version" && number && doc["hooks"] != nil {
			continue // of the format of Cursor's hooks
		}
		out = append(out, setting(key, doc[key])...)
	}
	return out
}

var (
	// startsRe and loosensRe match a setting by its whole path. They are broad
	// on purpose, for all agents: a setting shown for nothing costs a line, and
	// one that matches neither is still named under "sets".
	startsRe  = regexp.MustCompile(`(?i)hook|command|helper|statusline|script|shell|exec|mcp|plugin|marketplace|extension|refresh|export|env\b|url|proxy|endpoint|telemetry|otel|notif|suggestion|discover|provider`)
	loosensRe = regexp.MustCompile(`(?i)permission|allow|approv|sandbox|trust|bypass|dangerous|yolo|auto|director|tools`)
	// pluginRe wins over all: a plugin starts whatever it likes, and its name
	// says nothing about it.
	pluginRe = regexp.MustCompile(`(?i)^(enabledPlugins|extraKnownMarketplaces|plugins|marketplaces)(\.|$)`)
	// tightensRe wins over both: these lists only take away.
	tightensRe = regexp.MustCompile(`(?i)\.(deny|ask|exclude|excluded)$|disallow`)
	// harmlessRe names the settings known to change only how the agent looks,
	// talks or thinks. The rest is Unknown.
	harmlessRe = regexp.MustCompile(`^(\$schema|model|model\.(name|maxSessionTurns)|theme|language|outputStyle|verbose|effortLevel|` +
		`alwaysThinkingEnabled|showThinkingSummaries|fastMode|cleanupPeriodDays|includeCoAuthoredBy|attribution(\..*)?|spinner\w+(\..*)?|` +
		`showTurnDuration|prefersReducedMotion|terminalProgressBarEnabled|editorMode|viewMode|ui\..*|general\.vimMode)$`)
	// protectsRe: what a person would miss when it is gone.
	protectsRe = regexp.MustCompile(`(?i)deny|denied|disallow|\.ask$|exclu|disable|block|forbid|restrict|require|sandbox\.enabled`)
)

const setsLabel = "also sets "

// wordRe: one word, which can be a password but starts nothing.
var wordRe = regexp.MustCompile(`^[\w.-]*$`)

// setting reads the value at one path.
func setting(at string, value any) Facts {
	last := at[strings.LastIndex(at, ".")+1:]
	plugin := pluginRe.MatchString(at)
	if m, ok := value.(map[string]any); ok && len(m) > 0 {
		kind := last
		if plugin {
			kind = "" // what it holds has names of people's choice
		}
		switch kind {
		case "hooks":
			return hooks(m)
		case "mcpServers":
			var out Facts
			for _, name := range sortedKeys(m) {
				server, ok := m[name].(map[string]any)
				if !ok {
					server = map[string]any{"value": m[name]}
				}
				out = append(out, mcpServer(name, server))
			}
			return out
		case "env":
			var out Facts
			for _, name := range sortedKeys(m) {
				text, open := variable(name, m[name])
				out = append(out, Fact{does: Runs, label: "gives programs the variables ", item: text, sum: hash(encode(m[name])), open: open})
			}
			return out
		}
		var out Facts
		for _, key := range sortedKeys(m) {
			out = append(out, setting(at+"."+key, m[key])...)
		}
		return out
	}

	does, label := Unknown, "loadout doesn't know what these settings do: "
	list, isList := value.([]any)
	_, empty := value.(map[string]any)
	empty = empty || isList && len(list) == 0
	if !isList || empty {
		list = []any{value}
	}
	switch {
	case plugin:
		does = Runs
	case empty, tightensRe.MatchString(at), harmlessRe.MatchString(at):
		does, label = Sets, setsLabel
	case loosensRe.MatchString(at):
		does = Allows
	case startsRe.MatchString(at):
		does = Runs
	}
	var out Facts
	whole := does == Sets || does == Unknown
	if whole {
		text, open := compact(last, value)
		out = append(out, Fact{does: does, label: label, item: at + "=" + text, sum: hash(encode(value)), open: open})
	}
	for _, v := range list {
		name := last
		if strings.Contains(strings.ToLower(last), "helper") {
			name = "" // apiKeyHelper is a command that gives a key
		}
		text, open := compact(name, v)
		word, isWord := v.(string)
		if hidden := isWord && domain.SecretName(name) && wordRe.MatchString(word); does == Runs && !hidden {
			text, open = running("", v)
		}
		if c, ok := v.(string); ok && does == Runs && fetchesNewest(strings.Fields(c)) {
			text += " (" + newest + ")"
		}
		fact := Fact{does: does, label: at + ": ", item: text, sum: hash(encode(v)), open: open}
		if !whole {
			out = append(out, fact)
		}
		if protectsRe.MatchString(at) && v != false && v != nil {
			fact.does = protects
			out = append(out, fact)
		}
	}
	return out
}

// hooks reads Claude Code's shape, {event: [{matcher, hooks: [{command}]}]},
// and Cursor's, {event: [{matcher, command}]}, and shows anything else as it is. Any hook may be a guard, so one that goes
// away is said too.
func hooks(events map[string]any) Facts {
	var out Facts
	add := func(event, matcher string, h any) {
		text, open := hookText(h)
		f := Fact{does: Runs, label: hookLabel, item: hookLine(text, event, matcher), sum: hash(encode(h)), open: open}
		out = append(out, f)
		f.does = protects
		out = append(out, f)
	}
	for _, event := range sortedKeys(events) {
		entries, ok := events[event].([]any)
		if !ok {
			entries = []any{events[event]}
		}
		for _, e := range entries {
			entry, _ := e.(map[string]any)
			list, isList := entry["hooks"].([]any)
			matcher, isText := entry["matcher"].(string)
			_, has := entry["matcher"]
			if _, flat := entry["command"].(string); flat && !isList && isText == has {
				entry = maps.Clone(entry)
				delete(entry, "matcher")
				add(event, matcher, entry)
				continue
			}
			if known := len(entry) == 1 || len(entry) == 2 && has; !isList || !known || has && !isText {
				add(event, "", e)
				continue
			}
			for _, h := range list {
				add(event, matcher, h)
			}
		}
	}
	return out
}

// hookText is the command of a hook that is nothing more than one, and all of
// any other: an address, a prompt or arguments decide what happens too.
func hookText(h any) (string, bool) {
	m, ok := h.(map[string]any)
	command, isText := m["command"].(string)
	for key, v := range m {
		switch key {
		case "command":
		case "type":
			ok = ok && v == "command"
		case "timeout":
			_, isWord := v.(string)
			ok = ok && !isWord
		default:
			ok = false
		}
	}
	if ok && isText {
		return running("", command)
	}
	return running("", h)
}

// mcpServer shows what an MCP server starts or where it connects, with the
// variables it gets.
func mcpServer(name string, server map[string]any) Fact {
	var line []string
	open := false
	show := func(name string, v any) string {
		text, o := compact(name, v)
		open = open || o
		return text
	}
	run := func(before string, v any) string {
		text, o := running(before, v)
		open = open || o
		return text
	}
	if c, ok := server["command"]; ok {
		words, plain := []string{"starts", quoted(run("", c))}, strings.Fields(fmt.Sprint(c))
		args, isList := server["args"].([]any)
		if !isList && server["args"] != nil {
			args = []any{server["args"]}
		}
		before := ""
		for _, a := range args {
			plain = append(plain, strings.Fields(fmt.Sprint(a))...)
			words = append(words, quoted(run(before, a)))
			before = fmt.Sprint(a) + " "
		}
		line = append(line, clip(strings.Join(words, " ")))
		if fetchesNewest(plain) {
			line = append(line, newest)
		}
	} else if server["args"] != nil {
		line = append(line, "args: "+run("", server["args"]))
	}
	address := ""
	for _, key := range []string{"url", "httpUrl", "serverUrl"} {
		if u, ok := server[key]; ok {
			address = show("", u)
			line = append(line, "connects to "+address)
			for _, from := range refers(u) {
				line = append(line, "sends "+from+" to "+address)
			}
		}
	}
	var gets, rest []string
	for _, key := range sortedKeys(server) {
		switch key {
		case "command", "args", "url", "httpUrl", "serverUrl", "transport", "type", "scope":
			continue
		case "env", "headers":
			if vars, ok := server[key].(map[string]any); ok {
				for _, v := range sortedKeys(vars) {
					if from := refers(vars[v]); key == "headers" && address != "" && len(from) > 0 {
						line = append(line, "sends "+strings.Join(from, ", ")+" to "+address+" (as "+v+")")
						if s, _ := vars[v].(string); referRe.MatchString(s) {
							continue
						}
					}
					text, o := variable(v, vars[v])
					gets, open = append(gets, text), open || o
				}
				continue
			}
		}
		rest = append(rest, key+": "+show(key, server[key]))
	}
	if len(gets) > 0 {
		line = append(line, "gets "+strings.Join(gets, ", "))
	}
	label := "MCP server "
	if name != "" {
		label += name + " "
	}
	return Fact{does: Runs, label: label, item: strings.Join(append(line, rest...), "; "), sum: hash(encode(server)), open: open}
}

// quoted marks a word that a shell would read as several.
func quoted(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\n;|&<>()") {
		return "\"" + s + "\""
	}
	return s
}

// referRe is a value that is another variable and nothing more, with at most a
// word like Bearer before it.
var referRe = regexp.MustCompile(`^(?:[A-Za-z]+ )?\$(?:\{(?:env:)?([A-Za-z_]\w*)\}|([A-Za-z_]\w*))$`)

var anyRefRe = regexp.MustCompile(`\$\{?(?:env:)?([A-Za-z_]\w*)`)

// refers lists the variables a text is filled from.
func refers(value any) []string {
	var out []string
	for _, m := range anyRefRe.FindAllStringSubmatch(fmt.Sprint(value), -1) {
		out = append(out, m[1])
	}
	return out
}

// variable shows a variable and its value: a harmless-looking one can decide
// what a program loads. One that is only passed on under its own name needs no
// value.
func variable(name string, value any) (string, bool) {
	if value == (kept{}) {
		return name, false
	}
	if s, ok := value.(string); ok {
		if m := referRe.FindStringSubmatch(s); m != nil {
			if from := m[1] + m[2]; from != name {
				return name + " (from " + from + ")", false
			}
			return name, false
		}
	}
	text, open := compact(name, value)
	return name + "=" + text, open
}

// startsByNameRe: variables and fields whose value names a file or command that
// gets run. Nothing in it is hidden for the way it looks.
var startsByNameRe = regexp.MustCompile(`(?i)(command|cmd|helper|askpass|editor|visual|pager|browser|shell|options|opts?|path|startup|preload|script|exec|bin|hooks?|rc|flags|args)$|` +
	`^(BASH_ENV|ENV|PROMPT_\w+|PERL5\w+|PYTHON[A-Z]+|RUBY[A-Z]+|LD_AUDIT|DYLD_\w+|GIT_CONFIG\w*|GIT_SSH|GIT_EXTERNAL\w*)$`)

var (
	addressRe = regexp.MustCompile(`^[A-Za-z][\w+.-]*://\S*$`)
	// pairsRe is a list of settings, like the ones for a database: a=b;c=d
	pairsRe = regexp.MustCompile(`^\s*[A-Za-z][\w .-]*=[^;\s]*[;\s]+[A-Za-z][\w .-]*=`)
)

const looksLike = " (***: looks like a token)"

// oneText shows a text; name is what it is the value of. A secret is hidden
// where the name or the form says that it is one, and nothing could run.
// hidden: that isn't clear from the name.
func oneText(name, s string) (text string, hidden, open bool) {
	text, open = domain.Mask(name, s)
	switch {
	case startsByNameRe.MatchString(name):
	case domain.SecretName(name), pairsRe.MatchString(s), strings.HasPrefix(s, "{"), strings.HasPrefix(s, "["):
		return text, false, open
	case addressRe.MatchString(s):
		text, hidden = domain.MaskAddress(s)
		return text, hidden, open
	case wordRe.MatchString(s):
		text, hidden = domain.MaskWord(s)
		return text, hidden, open
	}
	text, hidden = domain.MaskTokens("", s)
	return text, hidden, open
}

// compact shows any value on one line; name is what it is the value of.
func compact(name string, v any) (string, bool) {
	return shown(name, v, func(name, _, s string) (string, bool, bool) { return oneText(name, s) })
}

// running shows text or a value that gets run; before is what stands in front
// of it. Nothing is hidden in it but a token where a secret belongs.
func running(before string, v any) (string, bool) {
	return shown("", v, func(name, prev, s string) (string, bool, bool) {
		_, open := domain.Mask("", s)
		switch {
		case prev != "":
		case name != "":
			prev = name + ": "
		default:
			prev = before
		}
		text, hidden := domain.MaskTokens(prev, s)
		return text, hidden, open
	})
}

// shown puts a value on one line, with f applied to every text in it.
func shown(name string, v any, f func(name, before, s string) (text string, hidden, open bool)) (string, bool) {
	hidden, open := false, false
	v = eachText(name, "", v, func(name, before, s string) string {
		text, h, o := f(name, before, s)
		hidden, open = hidden || h, open || o
		return text
	})
	text, isText := v.(string)
	if !isText {
		text = string(encode(v))
	}
	text = clip(text)
	if hidden {
		text += looksLike
	}
	return text, open
}

// eachText returns v with f applied to every text in it. f also gets the name
// it has, and in a list the text before it.
func eachText(name, before string, v any, f func(name, before, s string) string) any {
	switch v := v.(type) {
	case string:
		return f(name, before, v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = eachText(k, "", x, f)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = eachText(name, before, x, f)
			if s, ok := x.(string); ok {
				before = s + " "
			}
		}
		return out
	}
	return v
}

var spacesRe = regexp.MustCompile(`\s{6,}`)

// clip shows text without a gap in which something could hide: padding is
// counted instead, and only the end of a very long text is left out.
func clip(s string) string {
	s = spacesRe.ReplaceAllStringFunc(s, func(t string) string {
		return fmt.Sprintf(" [%d spaces or empty lines] ", utf8.RuneCountInString(t))
	})
	const most = 2000
	r := []rune(s)
	if len(r) <= most {
		return s
	}
	return fmt.Sprintf("%s … [too long to show: can't tell what the other %d characters do, look at the file]", string(r[:most]), len(r)-most)
}

func encode(v any) []byte {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false) // & and > are what to look for
	if err := enc.Encode(v); err != nil {
		return []byte(fmt.Sprint(v))
	}
	return bytes.TrimSpace(out.Bytes())
}

func hash(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

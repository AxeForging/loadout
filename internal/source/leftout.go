package source

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/review"
	"github.com/AxeForging/loadout/internal/safetext"
	"github.com/AxeForging/loadout/internal/settings"
	"github.com/AxeForging/loadout/internal/store"
)

// Why something a source holds is not in the store.
const (
	LeftOutBroken   = "unreadable" // no agent could load it
	LeftOutTaken    = "name-taken" // an item from somewhere else has the name
	LeftOutSameName = "same-name"  // several folders share the name
	LeftOutNew      = "new"        // it came after the commit you have
	LeftOutNotTaken = "not-taken"  // it could be taken, and wasn't
	LeftOutKeptBack = "kept-back"  // you said no to the version the source has now
	LeftOutBadName  = "bad-name"   // it can only be taken under another name
)

// LeftOut is one item a source holds that is not in the store. Its name comes
// from the source and is only ever printed or compared.
type LeftOut struct {
	Kind   domain.ArtifactKind `json:"kind"`
	Name   string              `json:"name"`
	Reason string              `json:"reason"`
	Paths  []string            `json:"paths"` // the folders that share a name
	// Problem says what is wrong with an unreadable one.
	Problem string `json:"problem"`
	// Settings are what a settings file has to choose from.
	Settings []settings.Setting `json:"settings"`
	// Review says what a hook or an MCP server would run, and Needs which
	// variables the server is filled from.
	Review []review.Notice `json:"review"`
	Needs  []Need          `json:"needs"`
}

// Need is an environment variable an MCP server is filled from; its value is
// never looked at beyond whether there is one.
type Need struct {
	Name string `json:"name"`
	Set  bool   `json:"set"` // on this machine, where loadout runs
}

func needsOf(kind domain.ArtifactKind, files map[string][]byte) []Need {
	out := []Need{}
	if kind != domain.KindMCP {
		return out
	}
	spec, err := domain.ParseMCPSpec(files["mcp.yaml"])
	if err != nil {
		return out
	}
	for _, name := range spec.Needs() {
		out = append(out, Need{Name: name, Set: os.Getenv(name) != ""})
	}
	return out
}

// Needs lists the variables an item in the store is filled from.
func (m *Manager) Needs(id string) ([]Need, error) {
	art, _ := m.Store.Artifact(id)
	content, err := m.Store.Content(art)
	return needsOf(art.Kind, content.Files), err
}

func leftOut(f Found, reason string, paths ...string) LeftOut {
	l := LeftOut{Kind: f.Kind, Name: f.Name, Reason: reason, Paths: append([]string{}, paths...), Problem: f.Problem, Settings: f.offers(), Review: []review.Notice{}, Needs: []Need{}}
	if f.Problem == "" && (f.Kind == domain.KindHook || f.Kind == domain.KindMCP) {
		if files, err := f.files(); err == nil {
			l.Review = append(l.Review, f.review(files)...)
			l.Needs = needsOf(f.Kind, files)
		}
	}
	return l
}

// review says what an item you don't have would run.
func (f Found) review(files map[string][]byte) []review.Notice {
	return review.Of(domain.Artifact{ID: f.Name, Kind: f.Kind}, domain.Content{Files: files}, domain.Content{}, f.Path)
}

// never is why an item can't be taken, whatever the person wants, or "".
func (f Found) never() string {
	if f.Problem != "" {
		return LeftOutBroken
	}
	return ""
}

// badName: the item is taken only when a person gives it a name.
func (f Found) badName() error { return store.ValidateName(f.Name) }

// offered is the reason an item that could be taken is left out with: why, or
// that it needs another name.
func (f Found) offered(why string) string {
	if f.badName() != nil {
		return LeftOutBadName
	}
	return why
}

func sortLeftOut(items []LeftOut) {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Kind != items[j].Kind {
			return items[i].Kind < items[j].Kind
		}
		return items[i].Name < items[j].Name
	})
}

var kindWords = map[domain.ArtifactKind][2]string{
	domain.KindSkill:       {"skill", "skills"},
	domain.KindCommand:     {"command", "commands"},
	domain.KindHook:        {"hook", "hooks"},
	domain.KindInstruction: {"instruction", "instructions"},
	domain.KindMCP:         {"MCP server", "MCP servers"},
	domain.KindSettings:    {"settings file", "settings files"},
}

// KindWord is what people call an item of a kind.
func KindWord(kind domain.ArtifactKind) string { return kindWords[kind][0] }

// namesShown keeps a source with thousands of files from filling the screen;
// --json has them all.
const namesShown = 20

// Label is the item's name after the word for its kind: "MCP server github".
func (l LeftOut) Label() string { return kindWords[l.Kind][0] + " " + safetext.Quote(l.Name) }

// CountByKind says what the items are, one line per kind: "2 commands:
// deploy, ship". items is sorted, as every list here is.
func CountByKind(items []LeftOut) []string {
	var out []string
	for i := 0; i < len(items); {
		end := i
		for end < len(items) && items[end].Kind == items[i].Kind {
			end++
		}
		n := end - i
		word := kindWords[items[i].Kind][min(n, 2)-1]
		var names []string
		for _, it := range items[i:min(end, i+namesShown)] {
			name := safetext.Quote(it.Name)
			if len(it.Paths) > 0 {
				name += " (" + quoted(it.Paths) + ")"
			}
			if it.Problem != "" {
				name += " (" + it.Problem + ")"
			}
			names = append(names, name)
		}
		line := fmt.Sprintf("%d %s: %s", n, word, strings.Join(names, ", "))
		if n > namesShown {
			line += fmt.Sprintf(" and %d more", n-namesShown)
		}
		out = append(out, line)
		i = end
	}
	return out
}

// ItemWord names an item of a repo in a command to copy. A name that can't be
// one here gets its kind in front, so it is never read as an option and means
// one item only.
func ItemWord(kind domain.ArtifactKind, name string) string {
	if store.ValidateName(name) != nil {
		name = itemKey(kind, name)
	}
	return safetext.Word(name)
}

func quoted(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = safetext.Quote(n)
	}
	return strings.Join(out, ", ")
}

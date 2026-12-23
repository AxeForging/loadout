package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/AxeForging/loadout/internal/adapter"
	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

// An agent can have several folders on one machine: CLAUDE_CONFIG_DIR picks
// the one Claude Code uses, and every shell can pick another. What loadout
// installed into one says nothing about the others, so state.yaml keeps them
// apart: the default folder's records stay under the plain agent ID (the
// format of every existing state file), a moved folder's under
// "<agent>@<folder>". Loading shows the engine only the folders in use, under
// the plain agent ID, and saving puts everything back in its place.

// Prefixes of state file keys for targets outside the agent's folder.
const (
	userHomeKey  = "user-home::"
	movedHomeKey = "moved-home::"
	projectKey   = "project:"
)

// agentFolder is the folder an agent uses in this environment.
type agentFolder struct {
	moved string // adapter.Detection.MovedTo
	byVar bool   // a variable names the folder, maybe the default one
	// unknown: the variable can't be used, so no record is about this run.
	unknown bool
}

// owns reports whether a record of the state file is about this folder.
func (f agentFolder) owns(folder, key string) bool {
	switch {
	case f.unknown:
		return false
	case strings.HasPrefix(key, projectKey):
		return true // the project's file, whichever folder the agent uses
	case strings.HasPrefix(key, userHomeKey):
		return folder == f.moved && !f.byVar
	case strings.HasPrefix(key, movedHomeKey):
		return folder == f.moved && f.byVar
	}
	return folder == f.moved
}

func splitGroup(group string) (agent, folder string) {
	agent, folder, _ = strings.Cut(group, "@")
	return agent, folder
}

func joinGroup(agent, folder string) string {
	if folder == "" {
		return agent
	}
	return agent + "@" + folder
}

func (e *Engine) loadState() (state, error) {
	raw, err := readState(e.StatePath)
	if err != nil {
		return raw, err
	}
	raw.settle()
	st := state{
		Artifacts: map[string]map[string]map[string]string{},
		elsewhere: map[string]map[string]map[string]string{},
		folders:   map[string]agentFolder{},
		Yes:       raw.Yes,
		Choices:   raw.Choices,
		Made:      raw.Made,
	}
	if st.befores, err = e.readBefores(); err != nil {
		return raw, err
	}
	if e.Registry != nil {
		for _, ad := range e.Registry.All() {
			det, err := ad.Detect(context.Background())
			st.folders[string(ad.ID())] = agentFolder{moved: det.MovedTo(), byVar: det.HomeVar != "", unknown: err != nil}
		}
	}
	for art, groups := range raw.Artifacts {
		for group, files := range groups {
			agent, folder := splitGroup(group)
			f := st.folders[agent]
			if len(files) == 0 && f.owns(folder, "") {
				addRecords(st.Artifacts, art, agent, nil)
			}
			for key, hash := range files {
				if f.owns(folder, key) {
					addRecords(st.Artifacts, art, agent, map[string]string{key: hash})
				} else {
					addRecords(st.elsewhere, art, group, map[string]string{key: hash})
				}
			}
		}
	}
	return st, nil
}

// inFileForm is the inverse of loadState's split.
func (s state) inFileForm() state {
	out := state{Artifacts: map[string]map[string]map[string]string{}, Yes: s.Yes, Choices: s.Choices, Made: s.Made, Unfinished: s.Unfinished}
	for art, groups := range s.elsewhere {
		for group, files := range groups {
			addRecords(out.Artifacts, art, group, files)
		}
	}
	for art, agents := range s.Artifacts {
		for agent, files := range agents {
			folder := s.folders[agent].moved
			if len(files) == 0 {
				addRecords(out.Artifacts, art, joinGroup(agent, folder), nil)
			}
			for key, hash := range files {
				group := joinGroup(agent, folder)
				if strings.HasPrefix(key, projectKey) {
					group = agent
				}
				addRecords(out.Artifacts, art, group, map[string]string{key: hash})
			}
		}
	}
	return out
}

// group is the state file's name for an agent with the folder it uses now.
func (s state) group(agent domain.AgentID) string {
	return joinGroup(string(agent), s.folders[string(agent)].moved)
}

func addRecords(to map[string]map[string]map[string]string, art, group string, files map[string]string) {
	if to[art] == nil {
		to[art] = map[string]map[string]string{}
	}
	if to[art][group] == nil {
		to[art][group] = map[string]string{}
	}
	for key, hash := range files {
		to[art][group][key] = hash
	}
}

// FolderUse is the folder an agent uses in this environment, and the other
// places loadout installed into for the same agent.
type FolderUse struct {
	Agent domain.AgentID
	Home  string
	Var   string // the variable that chose Home, "" for the default folder
	Err   error  // the variable can't be used
	// Others is sorted by place.
	Others []OtherInstall
}

// OtherInstall is a place that holds installs this run doesn't use: another
// folder of the agent, or the other .claude.json.
type OtherInstall struct {
	Place     string
	Artifacts []string
}

// Folders reports FolderUse for every agent the filter wants. Read-only.
func (e *Engine) Folders(ctx context.Context, f Filter) ([]FolderUse, error) {
	st, err := e.loadState()
	if err != nil {
		return nil, err
	}
	var out []FolderUse
	for _, ad := range e.Registry.All() {
		if !f.wantsAgent(ad.ID()) {
			continue
		}
		det, err := ad.Detect(ctx)
		use := FolderUse{Agent: ad.ID(), Home: det.Home, Var: det.HomeVar, Err: err}
		places := map[string][]string{}
		for art, groups := range st.elsewhere {
			if !f.wantsArtifact(art) {
				continue
			}
			for place := range installPlaces(groups, ad.ID(), det) {
				places[place] = append(places[place], art)
			}
		}
		for place, arts := range places {
			sort.Strings(arts)
			use.Others = append(use.Others, OtherInstall{Place: place, Artifacts: arts})
		}
		sort.Slice(use.Others, func(i, j int) bool { return use.Others[i].Place < use.Others[j].Place })
		out = append(out, use)
	}
	return out, nil
}

// installPlaces lists where one artifact's set-apart records for an agent
// point, leaving out files that are gone.
func installPlaces(groups map[string]map[string]string, agent domain.AgentID, det adapter.Detection) map[string]bool {
	places := map[string]bool{}
	for group, files := range groups {
		id, folder := splitGroup(group)
		if id != string(agent) {
			continue
		}
		if folder == "" {
			folder = det.DefaultHome
		}
		for key := range files {
			place, file := folder, ""
			switch {
			case strings.HasPrefix(key, projectKey):
				continue
			case strings.HasPrefix(key, userHomeKey):
				file = filepath.Join(filepath.Dir(det.DefaultHome), strings.TrimPrefix(key, userHomeKey))
				place = file
			case strings.HasPrefix(key, movedHomeKey):
				file = filepath.Join(folder, strings.TrimPrefix(key, movedHomeKey))
				if folder == det.DefaultHome {
					place = file
				}
			default:
				file = filepath.Join(folder, filepath.FromSlash(key))
			}
			if _, err := os.Stat(file); err == nil {
				places[place] = true
			}
		}
	}
	return places
}

// updateState changes the install records on disk.
func (e *Engine) updateState(change func(*state)) error {
	return e.alone(func() error { return e.changeState(change) })
}

// alone runs fn while no other loadout program writes to agent folders or the
// install records.
func (e *Engine) alone(fn func() error) error {
	unlock, err := store.LockFile(filepath.Join(filepath.Dir(e.StatePath), "install.lock"))
	if err != nil {
		return err
	}
	defer unlock()
	return fn()
}

// changeState is updateState for callers that are alone already.
func (e *Engine) changeState(change func(*state)) error {
	st, err := e.loadState()
	if err != nil {
		return err
	}
	change(&st)
	if err := st.save(e.StatePath); err != nil {
		return fmt.Errorf("save state: %w", err)
	}
	return e.forgetReplaced(st.inFileForm())
}

package engine

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
	"github.com/goccy/go-yaml"
)

// state records what loadout installed on THIS machine: for every
// artifact × agent × target file, the hash of the rendered fragment at
// install time. It lives in the platform data dir, never in the store repo.
type state struct {
	// Artifacts: artifact ID → agent ID → target rel path → fragment hash.
	// Holds the agent folders in use; see folders.go for the others.
	Artifacts map[string]map[string]map[string]string `yaml:"artifacts"`
	// Yes: artifact ID → agent, with its folder if moved → hash of the content
	// the person said may run on this machine (see yes.go).
	Yes map[string]map[string]string `yaml:"yes,omitempty"`
	// Choices: agent, with its folder if moved → whose value counts where items
	// disagree about a setting (see choices.go).
	Choices map[string][]choice `yaml:"choices,omitempty"`
	// Made are the folders loadout made for installs (see made.go).
	Made []string `yaml:"made,omitempty"`
	// Unfinished is there while a run writes, and after one that was ended.
	Unfinished *unfinished `yaml:"unfinished,omitempty"`
	// befores is what settings items replaced, from a file of its own (see
	// replaced.go).
	befores allBefores
	// elsewhere holds, by the same keys as the file, the records of agent
	// folders that are not in use; save writes them back unchanged.
	elsewhere map[string]map[string]map[string]string
	folders   map[string]agentFolder
}

// readState reads the state file as it is. Engine code uses Engine.loadState,
// which sets the records of other agent folders apart.
func readState(path string) (state, error) {
	st := state{Artifacts: map[string]map[string]map[string]string{}}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return st, nil
		}
		return st, err
	}
	if err := domain.UnmarshalYAML(raw, &st); err != nil {
		return st, err
	}
	if st.Artifacts == nil {
		st.Artifacts = map[string]map[string]map[string]string{}
	}
	return st, nil
}

func (s state) save(path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	raw, err := yaml.Marshal(s.inFileForm())
	if err != nil {
		return err
	}
	return store.WriteFileAtomic(path, raw, 0o644)
}

func (s state) get(artifact, agent, relPath string) string {
	return s.Artifacts[artifact][agent][relPath]
}

// setGroup replaces the full file map for one artifact × agent. No files
// means nothing is installed, so there is no record.
func (s state) setGroup(artifact, agent string, files map[string]string) {
	if len(files) == 0 {
		s.removeGroup(artifact, agent)
		return
	}
	if s.Artifacts[artifact] == nil {
		s.Artifacts[artifact] = map[string]map[string]string{}
	}
	s.Artifacts[artifact][agent] = files
}

// removeGroup drops the install record for one artifact × agent entirely,
// pruning the artifact's top-level entry too once it has no agents left.
func (s state) removeGroup(artifact, agent string) {
	if s.Artifacts[artifact] == nil {
		return
	}
	delete(s.Artifacts[artifact], agent)
	if len(s.Artifacts[artifact]) == 0 {
		delete(s.Artifacts, artifact)
	}
}

// artifactIDs returns the sorted, deduplicated artifact IDs that have at
// least one install record for any agent.
func (s state) artifactIDs() []string {
	out := make([]string, 0, len(s.Artifacts))
	for id, agents := range s.Artifacts {
		if len(agents) > 0 {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

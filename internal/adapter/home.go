package adapter

import (
	"fmt"
	"os"
	"path/filepath"
)

// HomeRule says where an agent keeps its folder: Dir under the user's home,
// unless the agent's own variable names another place.
type HomeRule struct {
	Dir string // e.g. ".claude"
	Var string // e.g. "CLAUDE_CONFIG_DIR"; "" = the agent has none
	// VarDir is the folder below the variable's value ("" = the value itself).
	VarDir string
}

// Detect finds the agent's folder. An empty variable counts as unset, as it
// does for the agents. Anything but a full path is an error: the agents take
// it from the folder they are started in, without expanding ~, so it names
// another folder in every project and loadout can't know which one is meant.
func (r HomeRule) Detect() (Detection, error) {
	userHome, err := os.UserHomeDir()
	if err != nil {
		return Detection{}, err
	}
	det := Detection{DefaultHome: filepath.Join(userHome, r.Dir)}
	det.Home = det.DefaultHome
	if value := os.Getenv(r.Var); r.Var != "" && value != "" {
		if !filepath.IsAbs(value) {
			return Detection{DefaultHome: det.DefaultHome}, fmt.Errorf(
				"%s=%q is not a full path (~ is not expanded), so it means another folder in every directory — set the full path", r.Var, value)
		}
		det.HomeVar = r.Var
		det.Home = filepath.Join(value, r.VarDir)
	}
	info, err := os.Stat(det.Home)
	det.Installed = err == nil && info.IsDir()
	return det, nil
}

// DetectAt is Detect, or a look at the given folder when a test names one.
func (r HomeRule) DetectAt(override string) (Detection, error) {
	if override == "" {
		return r.Detect()
	}
	info, err := os.Stat(override)
	return Detection{Installed: err == nil && info.IsDir(), Home: override}, nil
}

// MovedTo is the agent's folder when a variable moved it, with links
// resolved, and "" while it is the default folder under any name.
func (d Detection) MovedTo() string {
	if d.HomeVar == "" {
		return ""
	}
	home := realPath(d.Home)
	if home == realPath(d.DefaultHome) {
		return ""
	}
	return home
}

// WhyNotInstalled explains Installed == false.
func (d Detection) WhyNotInstalled() string {
	if d.HomeVar != "" {
		return fmt.Sprintf("not installed (no folder at %s, set by %s)", d.Home, d.HomeVar)
	}
	return "not installed (home directory missing)"
}

func realPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return filepath.Clean(p)
}

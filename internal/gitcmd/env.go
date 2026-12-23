package gitcmd

import (
	"slices"
	"strings"
)

// repoVars are the variables that tell git which repository, index or object
// store to work on ('git rev-parse --local-env-vars'; a test compares the two).
var repoVars = []string{
	"GIT_ALTERNATE_OBJECT_DIRECTORIES",
	"GIT_COMMON_DIR",
	"GIT_CONFIG",
	"GIT_CONFIG_COUNT",
	"GIT_CONFIG_PARAMETERS",
	"GIT_DIR",
	"GIT_GRAFT_FILE",
	"GIT_IMPLICIT_WORK_TREE",
	"GIT_INDEX_FILE",
	"GIT_INTERNAL_SUPER_PREFIX",
	"GIT_NO_REPLACE_OBJECTS",
	"GIT_OBJECT_DIRECTORY",
	"GIT_PREFIX",
	"GIT_REPLACE_REF_BASE",
	"GIT_SHALLOW_FILE",
	"GIT_WORK_TREE",
}

// withoutRepo is environ without the variables above. Git exports them to hooks
// and some dotfiles setups export them for the whole shell; left in place,
// git would ignore the directory loadout runs it in and work on the person's
// own repository. Everything else stays, credentials included (SSH agent,
// askpass, helpers, tokens).
func withoutRepo(environ []string) []string {
	out := make([]string, 0, len(environ))
	for _, kv := range environ {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(repoVars, name) {
			out = append(out, kv)
		}
	}
	return out
}

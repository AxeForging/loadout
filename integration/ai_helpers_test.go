//go:build integration

package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

const draftedSkill = "---\nname: demo\ndescription: Drafts release notes. Use when a release is cut.\n---\n\n# Demo\n\n## When to use\n\nOn a release.\n"

// standIn puts a program of that name on PATH that notes how it was started
// and answers with reply. No model runs.
func standIn(t *testing.T, name, reply string) (bin, seen string) {
	t.Helper()
	dir := t.TempDir()
	mustWrite(t, filepath.Join(dir, "reply"), reply)
	bin = stubBin(t, map[string]string{name: `d='` + dir + `'
printf '%s\n' "$@" > "$d/args"
{ pwd; ls -A; } > "$d/cwd"
prev=
for a in "$@"; do [ "$prev" = --admin-policy ] && cat "$a" > "$d/policy"; prev=$a; done
cat "$d/reply"
`})
	return bin, dir
}

// The arguments were checked against the real programs (claude 2.1.356, codex
// 0.166.0, gemini 0.74.1, agy 1.6.2) and a server standing in for the model.
func TestAIHelpers_RunWithoutToolsServersOrProjectSettings(t *testing.T) {
	for _, tc := range []struct {
		name  string
		args  []string // each must follow the one before in the call
		warns string   // what stays possible, said before the run
	}{
		{"claude", []string{"--tools\n\n", "--strict-mcp-config\n", "--setting-sources\n\n", "--disable-slash-commands\n", "--no-session-persistence\n"}, ""},
		{"codex", []string{"--ephemeral\n", "--ignore-user-config\n", "--ignore-rules\n", "--sandbox\nread-only\n", "approval_policy=never\n", "web_search=disabled\n", "features.shell_tool=false\n", "features.unified_exec=false\n", "features.code_mode_host=false\n", "features.hooks=false\n", "features.apps=false\n", "features.plugins=false\n", "features.view_image=false\n"}, "sub-agents"},
		{"gemini", []string{"--admin-policy\n", "--extensions\nnone\n", "--allowed-mcp-server-names\n"}, "your own hooks still run"},
		{"agy", []string{"--sandbox\n", "--disable-slash-commands\n", "--settings\n", `"command(*)"`, `"mcp(*)"`, `"read_file(*)"`, `"write_file(*)"`}, "hooks and MCP servers still start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.mustRun("init")
			bin, seen := standIn(t, tc.name, draftedSkill)
			project := t.TempDir()
			mustWrite(t, filepath.Join(project, "CLAUDE.md"), "x")
			call := []string{"new", "skill", "demo", "--ai", "draft release notes", "--runner", tc.name}

			if tc.warns != "" {
				out, _ := e.runIn(project, bin, "n\n", call...)
				if exists(filepath.Join(seen, "args")) {
					t.Fatalf("ran before the person agreed:\n%s", out)
				}
				wantContains(t, beforeQuestion(t, out), tc.warns)
			}
			out, err := e.runIn(project, bin, "", append(call, "--yes")...)
			if err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			wantContains(t, out, tc.warns)
			wantContains(t, mustRead(t, filepath.Join(seen, "args")), tc.args...)
			cwd := strings.SplitN(mustRead(t, filepath.Join(seen, "cwd")), "\n", 2)
			if cwd[0] == project || cwd[1] != "" || exists(cwd[0]) {
				t.Errorf("must run in an empty folder that is gone afterwards, ran in %q with %q", cwd[0], cwd[1])
			}
			if tc.name == "gemini" {
				wantContains(t, mustRead(t, filepath.Join(seen, "policy")), `toolName = "*"`, `decision = "deny"`)
			}
			if !exists(e.store("skills", "demo", "SKILL.md")) {
				t.Error("the draft was not written")
			}
		})
	}
}

func TestAIHelpers_ShowTheWholeDraftAndWhatItRuns(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	bin, _ := standIn(t, "claude", draftedSkill+strings.Repeat("line\n", 40)+"!`git status`\n")
	out, _ := e.runIn("", bin, "n\n", "new", "skill", "demo", "--ai", "x")
	wantContains(t, beforeQuestion(t, out), "What this can run or allow", "runs when it is used: `git status`", "line\n!`git status`")
	if exists(e.store("skills", "demo")) {
		t.Error("written without a yes")
	}
}

func TestAIHelpers_WizardShowsTheDiffBeforeReplacing(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	bin, _ := standIn(t, "claude", "# New text\n\nUse the made-up tool.\n")
	// The first yes writes the templates; the second question is refused.
	out, _ := e.runIn("", bin, "y\nn\n", "wizard", "--preset", "go-cli", "--ai")
	_, after, ok := strings.Cut(out, "[y/N]")
	if !ok {
		t.Fatal(out)
	}
	wantContains(t, beforeQuestion(t, after), "+Use the made-up tool.", "\n-", "testing")
	if strings.Contains(mustRead(t, e.store("instructions", "testing.md")), "made-up") {
		t.Error("replaced without a yes")
	}
	if out, err := e.runIn("", bin, "", "wizard", "--preset", "go-cli", "--ai", "--yes"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}

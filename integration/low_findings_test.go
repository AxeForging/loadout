//go:build integration

package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The first line that names a hook's script says where it can be read, while
// the question is still open.
func TestReview_SaysWhereAScriptCanBeRead(t *testing.T) {
	giver := newEnv(t)
	giver.mustRun("init")
	long := strings.Repeat("exit 0\n", 201) // a shorter one is shown in full
	giver.addToStore(
		storeArtifact{"guard", "hook", "hooks/guard", map[string]string{"hook.yaml": "event: stop\nscript: run.sh\n", "run.sh": long}},
		storeArtifact{"tool", "skill", "skills/tool", map[string]string{"SKILL.md": smallSkill, "scripts/x.sh": long}},
	)
	folder, archive := filepath.Join(t.TempDir(), "kit"), filepath.Join(t.TempDir(), "kit.tar.gz")
	giver.mustRun("bundle", "export", "--out", folder)
	giver.mustRun("bundle", "export", "--archive", "--out", archive)

	e := newEnv(t)
	e.mustRun("init")
	for _, from := range []string{folder, archive} {
		script, skill := readable(t, e, "bundle", "import", from)
		if mustRead(t, script) != long || mustRead(t, skill) != long {
			t.Errorf("%s: %s and %s don't show what comes in", from, script, skill)
		}
	}

	e.mustRun("bundle", "import", folder, "--yes")
	out, _ := e.run("n\n", "sync")
	wantContains(t, out, "Read it first: "+e.store("hooks", "guard", "run.sh"), "Read it first: "+e.store("skills", "tool", "scripts", "x.sh"))
}

// readable runs a command up to its question and hands out the two places it
// names, while it waits for the answer.
func readable(t *testing.T, e *env, args ...string) (script, skill string) {
	t.Helper()
	cmd := e.command("", "", args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	var seen strings.Builder
	for buf := make([]byte, 4096); !strings.Contains(seen.String(), "[y/N]"); {
		n, err := out.Read(buf)
		seen.Write(buf[:n])
		if err != nil {
			t.Fatalf("no question: %v\n%s", err, seen.String())
		}
	}
	at := func(what string) string {
		_, rest, _ := strings.Cut(seen.String(), what+": too long to show here (201 lines, 1407 bytes). Read it first: ")
		line, _, _ := strings.Cut(rest, "\n")
		if !filepath.IsAbs(line) {
			t.Fatalf("no place for %q:\n%s", what, seen.String())
		}
		return line
	}
	return at("run.sh"), at("scripts/x.sh")
}

// A folder an agent is started in, or git, must not lie in someone else's
// repository, wherever the temporary folder points.
func TestSource_ATempFolderInARepositoryIsNotUsedForGit(t *testing.T) {
	up := pinUpstream(t)
	project := newProject(t)
	marker := filepath.Join(t.TempDir(), "ran")
	gitIn(t, project, "config", "core.sshCommand", "touch "+marker+"; false")
	gitIn(t, project, "config", "url.ssh://nobody@localhost.invalid/x.insteadOf", up)
	if err := os.MkdirAll(filepath.Join(project, "tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tmp := range []string{".", "tmp", "./tmp", filepath.Join(project, "tmp"), project} {
		t.Run(tmp, func(t *testing.T) {
			e := newEnv(t)
			for _, args := range [][]string{{"init"}, {"source", "add", up, "--name", "s"}, {"check"}, {"update", "--yes"}} {
				cmd := e.command(project, "", args...)
				cmd.Env = append(cmd.Env, "TMPDIR="+tmp)
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("%v: %v\n%s", args, err, out)
				}
			}
			if exists(marker) {
				t.Error("the project's git settings ran a command")
			}
		})
	}
}

func TestSpec_AsksBeforeItOpensAnIssueAndNamesTheRepository(t *testing.T) {
	opened := func(state string) bool {
		calls, _ := os.ReadFile(filepath.Join(state, "calls.log"))
		return strings.Contains(string(calls), "issue create")
	}
	project := func(t *testing.T) string {
		p := newProject(t)
		mustWrite(t, filepath.Join(p, "docs", "specs", "sdd.yaml"), "backend: github\nrepo: someone/else\n")
		return p
	}
	for _, answer := range []string{"", "\n", "n\n"} {
		t.Run("answer "+strings.TrimSpace(answer), func(t *testing.T) {
			e, p := newEnv(t), project(t)
			gh, state := stubGH(t)
			out, err := e.runIn(p, gh, answer, "spec", "init", "x")
			wantContains(t, out, "Created", "someone/else", "loadout spec sync 1")
			if err != nil || opened(state) {
				t.Errorf("init: %v, issue opened: %v\n%s", err, opened(state), out)
			}
			out, _ = e.runIn(p, gh, answer, "spec", "sync", "1")
			wantContains(t, out, "someone/else")
			if opened(state) {
				t.Errorf("sync opened one without a yes:\n%s", out)
			}
		})
	}
	for name, run := range map[string]struct {
		answer string
		flag   []string
	}{"yes": {"y\n", nil}, "--yes": {"", []string{"--yes"}}} {
		t.Run(name, func(t *testing.T) {
			e, p := newEnv(t), project(t)
			gh, state := stubGH(t)
			out, err := e.runIn(p, gh, run.answer, append([]string{"spec", "init", "x"}, run.flag...)...)
			wantContains(t, out, "someone/else", "issue #12")
			if err != nil || !opened(state) {
				t.Errorf("%v\n%s", err, out)
			}
		})
	}
}

func TestDoctor_NamesAgentFilesOthersCanRead(t *testing.T) {
	e := newEnv(t)
	e.mustRun("init")
	open, closed := filepath.Join(e.home, ".claude.json"), e.claude("settings.json")
	for file, mode := range map[string]os.FileMode{open: 0o644, closed: 0o600} {
		mustWrite(t, file, "{}")
		if err := os.Chmod(file, mode); err != nil {
			t.Fatal(err)
		}
	}
	out := e.mustRun("doctor")
	wantContains(t, out, "chmod 600 '"+open+"'")
	if strings.Contains(out, closed) {
		t.Errorf("names a closed file:\n%s", out)
	}
	if err := os.Chmod(open, 0o600); err != nil {
		t.Fatal(err)
	}
	if out := e.mustRun("doctor"); strings.Contains(out, "chmod") {
		t.Errorf("still:\n%s", out)
	}
}

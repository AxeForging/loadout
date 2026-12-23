package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestIsAuthFailure_RecognisesGitsCredentialErrors(t *testing.T) {
	for msg, want := range map[string]bool{
		"fatal: Authentication failed for 'https://github.com/o/r/'":                                true,
		"fatal: could not read Username for 'https://github.com': terminal prompts disabled":        true,
		"fatal: could not read Password for 'https://x@host.test': No such device or address":       true,
		"fatal: unable to access 'https://host.test/r.git/': The requested URL returned error: 401": true,
		"fatal: unable to access 'https://host.test/r.git/': The requested URL returned error: 403": true,
		"remote: Invalid username or password.":                                                     true,
		"fatal: repository 'https://github.com/o/r/' not found":                                     false,
		"fatal: unable to access 'https://host.test/r.git/': The requested URL returned error: 404": false,
		"fatal: unable to access 'https://host.test/': Could not resolve host: host.test":           false,
		"fatal: Remote branch nope not found in upstream origin":                                    false,
		"": false,
	} {
		if got := IsAuthFailure(msg); got != want {
			t.Errorf("IsAuthFailure(%q) = %v, want %v", msg, got, want)
		}
	}
}

func TestAuthHint_PointsAtGhOnlyForGithubWithGh(t *testing.T) {
	withGh := func(string) bool { return true }
	withoutGh := func(string) bool { return false }
	for _, tc := range []struct {
		url   string
		gh    func(string) bool
		want  string
		empty bool
	}{
		{url: "https://github.com/o/private", gh: withGh, want: "run `gh auth setup-git` once so git uses your gh login"},
		{url: "https://GitHub.com/o/private.git", gh: withGh, want: "gh auth setup-git"},
		{url: "https://github.com/o/private", gh: withoutGh, want: "git@github.com:o/private.git"},
		{url: "https://gitlab.com/g/sub/repo", gh: withGh, want: "git@gitlab.com:g/sub/repo.git"},
		{url: "https://git.corp.test/team/skills.git", gh: withoutGh, want: "credential helper"},
		{url: "git@github.com:o/private.git", gh: withGh, empty: true},
		{url: "ssh://git@github.com/o/private.git", gh: withGh, empty: true},
		{url: "/home/me/skills", gh: withGh, empty: true},
	} {
		got := authHint(tc.url, tc.gh)
		if tc.empty {
			if got != "" {
				t.Errorf("authHint(%q) = %q, want none (not https)", tc.url, got)
			}
			continue
		}
		if !strings.Contains(got, tc.want) || strings.Contains(got, "\n") {
			t.Errorf("authHint(%q) = %q, want one line containing %q", tc.url, got, tc.want)
		}
		if strings.Contains(tc.url, "github") && !tc.gh("") && strings.Contains(got, "gh auth") {
			t.Errorf("without gh on PATH the hint must not suggest it: %q", got)
		}
	}
}

// fakeBin puts executable shell scripts on a PATH of their own (nothing
// else), so the test controls exactly which programs loadout finds.
func fakeBin(t *testing.T, scripts map[string]string) {
	t.Helper()
	dir := t.TempDir()
	for name, body := range scripts {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

const failingAuthGit = `echo "fatal: could not read Username for 'https://github.com': terminal prompts disabled" >&2
exit 128
`

func TestGitFailure_AuthHintThroughARealProcess(t *testing.T) {
	for _, tc := range []struct {
		name   string
		gh     bool
		url    string
		want   string
		forbid string
	}{
		{name: "github with gh", gh: true, url: "https://github.com/o/private", want: "gh auth setup-git"},
		{name: "github without gh", url: "https://github.com/o/private", want: "credential helper", forbid: "gh auth"},
		{name: "other host", gh: true, url: "https://git.corp.test/t/s.git", want: "credential helper", forbid: "gh auth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scripts := map[string]string{"git": failingAuthGit}
			if tc.gh {
				// loadout only looks gh up; were it ever run, this would fail the test.
				scripts["gh"] = "echo gh-was-run >&2; exit 99\n"
			}
			fakeBin(t, scripts)
			_, err := lsRemote(context.Background(), tc.url, "")
			if err == nil {
				t.Fatal("the fake git fails")
			}
			msg := err.Error()
			if !strings.Contains(msg, "terminal prompts disabled") || !strings.Contains(msg, tc.want) {
				t.Errorf("error should keep git's message and add %q:\n%s", tc.want, msg)
			}
			if tc.forbid != "" && strings.Contains(msg, tc.forbid) {
				t.Errorf("error must not mention %q:\n%s", tc.forbid, msg)
			}
			if strings.Contains(msg, "gh-was-run") || strings.Count(msg, "hint:") != 1 {
				t.Errorf("exactly one hint line, gh never run:\n%s", msg)
			}

			m := newManager(t)
			_, err = m.Add(context.Background(), "team", tc.url, "", "", nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("source add should carry the hint: %v", err)
			}
		})
	}
}

func TestGitFailure_NonAuthErrorsGetNoHint(t *testing.T) {
	fakeBin(t, map[string]string{
		"git": "echo \"fatal: repository 'https://github.com/o/r/' not found\" >&2\nexit 128\n",
		"gh":  "exit 0\n",
	})
	_, err := lsRemote(context.Background(), "https://github.com/o/r", "")
	if err == nil || strings.Contains(err.Error(), "hint:") {
		t.Fatalf("a not-found error needs no auth hint: %v", err)
	}
}

// The failures loadout explains are recognised by git's English text: git
// must run in the C locale whatever the person's (a Spanish git says "Rama
// remota … no encontrada" and no hint would be added).
func TestGit_RunsInTheCLocale(t *testing.T) {
	t.Setenv("LC_ALL", "es_ES.UTF-8")
	t.Setenv("LANG", "es_ES.UTF-8")
	fakeBin(t, map[string]string{"git": "echo \"locale=$LC_ALL\" >&2\nexit 1\n"})
	_, err := git(context.Background(), "", "status")
	if err == nil || !strings.Contains(err.Error(), "locale=C") {
		t.Fatalf("git should run with LC_ALL=C: %v", err)
	}
}

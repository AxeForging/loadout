package store

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
)

func TestValidateSourceURL_AcceptsAllowListedForms(t *testing.T) {
	for _, url := range []string{
		"https://github.com/acme/skills.git",
		"https://github.com/acme/skills",
		"https://[2001:db8::1]/acme/skills.git",
		"ssh://git@github.com/acme/skills.git",
		"ssh://git@host.example:2222/acme/skills.git",
		"git@github.com:acme/skills.git",
		"deploy@git.internal:team/skills",
		"github.com:acme/skills.git",
		"http://127.0.0.1:8080/skills.git",
		"http://localhost/skills.git",
		"http://[::1]:9418/skills.git",
		"/home/me/repos/skills",
		"file:///home/me/repos/skills",
	} {
		if err := ValidateSourceURL(url); err != nil {
			t.Errorf("ValidateSourceURL(%q) = %v, want accepted", url, err)
		}
	}
}

func TestValidateSourceURL_RefusesOptionsCommandTransportsAndUnsafeForms(t *testing.T) {
	cases := map[string]string{
		"":                                  "required",
		"--upload-pack=touch /tmp/x":        "starts with '-'",
		"-cprotocol.ext.allow=always":       "starts with '-'",
		"ext::sh -c touch% /tmp/x":          "whitespace",
		"ext::sh%20-c%20id":                 "transport",
		"fd::3":                             "transport",
		"fd::3,4/x":                         "transport",
		"git://github.com/acme/skills.git":  "git://",
		"http://github.com/acme/skills.git": "http://",
		"ftp://example.com/skills.git":      "ftp://",
		"file://host/skills":                "file://",
		"file://relative":                   "file://",
		"https:///no-host":                  "host",
		"https://-oProxyCommand=x/repo":     "host",
		"ssh://-oProxyCommand=touch/x":      "host",
		"-oProxyCommand=x:repo":             "starts with '-'",
		"git@-oProxyCommand=x:repo":         "not an accepted",
		"relative/path":                     "not an accepted",
		"./skills":                          "not an accepted",
		"host:-x":                           "not an accepted",
		"https://github.com/acme/\nskills":  "control",
		"https://github.com/acme/sk ills":   "whitespace",
		"https://github.com/acme/\x00":      "control",
		// A token in the URL would be saved in the lock file teams share.
		"https://ghp_abc123@github.com/acme/skills":     "credentials",
		"https://oauth2:tok@gitlab.com/acme/skills.git": "credentials",
		"https://me:pw@github.com/acme/skills":          "credentials",
		"http://me:pw@localhost/skills.git":             "credentials",
		"ssh://git:secret@github.com/acme/skills.git":   "credentials",
	}
	for url, want := range cases {
		err := ValidateSourceURL(url)
		if err == nil {
			t.Errorf("ValidateSourceURL(%q) accepted, want refused", url)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateSourceURL(%q) = %q, want it to mention %q", url, err, want)
		}
		if strings.Contains(err.Error(), "\n") {
			t.Errorf("ValidateSourceURL(%q) error spans lines: %q", url, err)
		}
		if url != "" && !strings.Contains(err.Error(), "accepted:") {
			t.Errorf("ValidateSourceURL(%q) error does not list the accepted forms: %q", url, err)
		}
	}
}

func TestValidateGitRef(t *testing.T) {
	for _, ref := range []string{"", "main", "v1.2.0", "release/2026-q1", "feature_x"} {
		if err := ValidateGitRef(ref); err != nil {
			t.Errorf("ValidateGitRef(%q) = %v, want accepted", ref, err)
		}
	}
	for _, ref := range []string{
		"-x", "--upload-pack=touch x", "/abs/repo", "main/", "a..b", "a b", "a\tb",
		"a\x01b", "a~1", "a^", "a:b", "a?", "a*", "a[", `a\b`, "a@{1}", "@", "x.lock", "a//b", ".hidden", "a/.b", "end.",
		strings.Repeat("a1", 20), strings.Repeat("A1", 20), strings.Repeat("a1", 32),
	} {
		if err := ValidateGitRef(ref); err == nil {
			t.Errorf("ValidateGitRef(%q) accepted, want refused", ref)
		}
	}
}

func TestValidateSourceRef_NamesTheSourceAndChecksEveryField(t *testing.T) {
	good := domain.SourceRef{Name: "team-skills", URL: "https://github.com/acme/skills.git", Ref: "main", Commit: strings.Repeat("a", 40), Subdir: "skills/core"}
	if err := ValidateSourceRef(good); err != nil {
		t.Fatalf("ValidateSourceRef(good) = %v", err)
	}
	noCommit := good
	noCommit.Commit = ""
	if err := ValidateSourceRef(noCommit); err != nil {
		t.Fatalf("an empty commit (not pinned yet) should be accepted: %v", err)
	}
	sha256Commit := good
	sha256Commit.Commit = strings.Repeat("b", 64)
	if err := ValidateSourceRef(sha256Commit); err != nil {
		t.Fatalf("a SHA-256 commit should be accepted: %v", err)
	}

	bad := map[string]func(r *domain.SourceRef){
		"url":    func(r *domain.SourceRef) { r.URL = "ext::sh -c id" },
		"ref":    func(r *domain.SourceRef) { r.Ref = "--upload-pack=id" },
		"commit": func(r *domain.SourceRef) { r.Commit = "--output=/tmp/x" },
		"subdir": func(r *domain.SourceRef) { r.Subdir = "../../outside" },
		// previous is a commit hash from a shared file: same rule as commit.
		"previous":       func(r *domain.SourceRef) { r.Previous = "--output=/tmp/x" },
		"short previous": func(r *domain.SourceRef) { r.Previous = "abc1234" },
		"heldAt":         func(r *domain.SourceRef) { r.HeldAt = "-x" },
		"heldAt escape":  func(r *domain.SourceRef) { r.HeldAt = "v1\x1b[2J" },
	}
	for field, mutate := range bad {
		r := good
		mutate(&r)
		err := ValidateSourceRef(r)
		if err == nil {
			t.Errorf("bad %s accepted", field)
			continue
		}
		if !strings.Contains(err.Error(), `source "team-skills"`) {
			t.Errorf("bad %s: error does not name the source: %q", field, err)
		}
	}
	badName := good
	badName.Name = "../escape"
	if err := ValidateSourceRef(badName); err == nil {
		t.Error("a name that escapes the cache dir was accepted")
	}
	for _, subdir := range []string{"/etc", "..", "a/../../b", "-x", "a\nb"} {
		r := good
		r.Subdir = subdir
		if err := ValidateSourceRef(r); err == nil {
			t.Errorf("subdir %q accepted", subdir)
		}
	}
}

func TestValidateSourceRef_AcceptsHoldAndPreviousPin(t *testing.T) {
	r := domain.SourceRef{
		Name: "team", URL: "https://github.com/acme/skills.git", Commit: strings.Repeat("a", 40),
		Held: true, HeldAt: "v1.2.0", Previous: strings.Repeat("c", 40),
	}
	if err := ValidateSourceRef(r); err != nil {
		t.Fatalf("a held source with a previous pin should be accepted: %v", err)
	}
}

func TestValidateRevision_AcceptsTagsBranchesAndCommitPrefixes(t *testing.T) {
	for _, rev := range []string{"v1.2.0", "main", "release/2026-q1", "abc1", "0123456789abcdef0123456789abcdef01234567", "ABCDEF12"} {
		if err := ValidateRevision(rev); err != nil {
			t.Errorf("ValidateRevision(%q) = %v, want accepted", rev, err)
		}
	}
}

func TestValidateRevision_RefusesOptionsControlCharactersAndRevisionSyntax(t *testing.T) {
	cases := map[string]string{
		"":                       "required",
		"-x":                     "starts with '-'",
		"--output=/tmp/x":        "starts with '-'",
		"--upload-pack=touch x":  "whitespace",
		"v1\x00":                 "control",
		"v1\x1b[2J":              "control",
		"v1 v2":                  "whitespace",
		"HEAD~1":                 "~",
		"main^":                  "~",
		"HEAD@{1}":               "@{",
		"a..b":                   "not a valid",
		"refs/tags/x:refs/x":     "~",
		strings.Repeat("a", 300): "longer than 255",
	}
	for rev, want := range cases {
		err := ValidateRevision(rev)
		if err == nil {
			t.Errorf("ValidateRevision(%q) accepted, want refused", rev)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ValidateRevision(%q) = %q, want it to mention %q", rev, err, want)
		}
	}
}

func TestIsCommitPrefix(t *testing.T) {
	for rev, want := range map[string]bool{"abc1": true, "ABC123": true, "abc": false, "v1.0": false, "abcg": false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false} {
		if got := IsCommitPrefix(rev); got != want {
			t.Errorf("IsCommitPrefix(%q) = %v, want %v", rev, got, want)
		}
	}
}

func TestIsLocalSourceURL(t *testing.T) {
	for url, want := range map[string]bool{
		"/home/me/skills":             true,
		"file:///home/me/skills":      true,
		"https://github.com/a/b":      false,
		"git@github.com:a/b.git":      false,
		"ssh://git@github.com/a/b":    false,
		"http://127.0.0.1/skills.git": false,
	} {
		if got := IsLocalSourceURL(url); got != want {
			t.Errorf("IsLocalSourceURL(%q) = %v, want %v", url, got, want)
		}
	}
}

func TestValidateSourceURL_RefusalDoesNotRepeatTheCredential(t *testing.T) {
	for _, url := range []string{
		"https://ghp_SECRETTOKEN@github.com/acme/skills",
		"https://me:SECRETTOKEN@github.com/acme/skills",
		"ssh://git:SECRETTOKEN@github.com/acme/skills.git",
	} {
		err := ValidateSourceURL(url)
		if err == nil {
			t.Fatalf("ValidateSourceURL(%q) accepted, want refused", url)
		}
		if strings.Contains(err.Error(), "SECRETTOKEN") {
			t.Errorf("the refusal repeats the credential (it ends up in terminals and logs): %v", err)
		}
		if !strings.Contains(err.Error(), "github.com/acme/skills") {
			t.Errorf("the refusal should still name the repository: %v", err)
		}
	}
}

func TestLooksLikeShortHash(t *testing.T) {
	for rev, want := range map[string]bool{
		"0a6e4d4": true, "0A6E4D4E": true, strings.Repeat("a1", 19) + "b": true,
		"0a6e4d": false, "20240115": false, "202401151230": false, "81156684": true, "20249915": true, "123456": false, "facade0": true, "deadbeef": false, "v1a2b3c": false, "": false,
		strings.Repeat("a1", 20): false, strings.Repeat("a1", 32): false, // whole hashes
	} {
		if got := LooksLikeShortHash(rev); got != want {
			t.Errorf("LooksLikeShortHash(%q) = %v, want %v", rev, got, want)
		}
	}
}

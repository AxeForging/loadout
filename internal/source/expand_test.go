package source

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/store"
)

func noLocalPaths(string) bool { return false }

func TestExpandAdd_ShorthandAndPageLinks(t *testing.T) {
	for _, tc := range []struct {
		in, ref, subdir string
		want            Expansion
	}{
		{in: "owner/repo", want: Expansion{URL: "https://github.com/owner/repo", Expanded: true}},
		{in: "Axe.Forging/skills_2-x", want: Expansion{URL: "https://github.com/Axe.Forging/skills_2-x", Expanded: true}},
		{
			in:   "https://github.com/owner/repo/tree/main/skills/review",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "skills/review", Expanded: true, RefFromLink: true},
		},
		{in: "https://github.com/owner/repo/tree/v1.2.0", want: Expansion{URL: "https://github.com/owner/repo", Ref: "v1.2.0", Expanded: true, RefFromLink: true}},
		{
			in:   "https://github.com/owner/repo/tree/main/skills/",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "skills", Expanded: true, RefFromLink: true},
		},
		{
			in:   "https://github.com/owner/repo.git/tree/main/skills",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "skills", Expanded: true, RefFromLink: true},
		},
		{
			in:   "https://GitHub.com/owner/repo/tree/main/skills?tab=readme#top",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "skills", Expanded: true, RefFromLink: true},
		},
		{
			in:   "https://github.com/owner/repo/blob/main/skills/review/SKILL.md",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "skills/review", Expanded: true, RefFromLink: true},
		},
		{
			in:   "https://github.com/owner/repo/blob/main/SKILL.md",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Expanded: true, RefFromLink: true},
		},
		// A ref with a slash can't be told from a path: the first segment is the ref.
		{
			in:   "https://github.com/owner/repo/tree/feature/x/skills",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "feature", Subdir: "x/skills", Expanded: true, RefFromLink: true},
		},
		// Explicit flags win over what the link implies.
		{
			in: "https://github.com/owner/repo/tree/feature/x/skills", ref: "feature/x", subdir: "skills",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "feature/x", Subdir: "skills", Expanded: true},
		},
		{in: "owner/repo", ref: "dev", subdir: "s", want: Expansion{URL: "https://github.com/owner/repo", Ref: "dev", Subdir: "s", Expanded: true}},
		// GitLab: groups nest, /-/ separates the project from the page.
		{
			in:   "https://gitlab.com/group/sub/repo/-/tree/main/skills",
			want: Expansion{URL: "https://gitlab.com/group/sub/repo", Ref: "main", Subdir: "skills", Expanded: true, RefFromLink: true},
		},
		{
			in:   "https://gitlab.com/group/repo/-/blob/v2/skills/lint/SKILL.md",
			want: Expansion{URL: "https://gitlab.com/group/repo", Ref: "v2", Subdir: "skills/lint", Expanded: true, RefFromLink: true},
		},
		// Percent-encoded segments are decoded, then checked.
		{
			in:   "https://github.com/owner/repo/tree/main/my%2Dskills",
			want: Expansion{URL: "https://github.com/owner/repo", Ref: "main", Subdir: "my-skills", Expanded: true, RefFromLink: true},
		},
	} {
		got, err := ExpandAdd(tc.in, tc.ref, tc.subdir, noLocalPaths)
		if err != nil {
			t.Errorf("ExpandAdd(%q) error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ExpandAdd(%q, ref %q, subdir %q) = %+v, want %+v", tc.in, tc.ref, tc.subdir, got, tc.want)
		}
		ref := domain.SourceRef{Name: "x", URL: got.URL, Ref: got.Ref, Subdir: got.Subdir}
		if err := store.ValidateSourceRef(ref); err != nil {
			t.Errorf("expansion of %q must pass validation: %v", tc.in, err)
		}
	}
}

// Everything else is returned untouched (flags kept) for the validator to judge.
func TestExpandAdd_OtherInputsAreUntouched(t *testing.T) {
	for _, in := range []string{
		"git@github.com:owner/repo.git",
		"https://github.com/owner/repo",
		"https://github.com/owner/repo.git",
		"https://github.com/owner/repo/",
		"https://github.com/owner/repo/pulls",
		"https://gitlab.com/group/repo",
		"ssh://git@github.com/owner/repo.git",
		"/abs/path/repo",
		"owner",
		"owner/repo/extra",
		"owner/repo/../..",
		"-x/repo",
		"owner/-repo",
		".hidden/repo",
		"owner/..",
		"own er/repo",
		// Hosts that only look like github/gitlab are never expanded.
		"https://github.com.evil.test/owner/repo/tree/main/skills",
		"https://evil.test/github.com/owner/repo/tree/main/x",
		"https://github.com:8443/owner/repo/tree/main/x",
		"http://github.com/owner/repo/tree/main/x",
		"",
	} {
		got, err := ExpandAdd(in, "r", "s", noLocalPaths)
		if err != nil {
			t.Errorf("ExpandAdd(%q) error = %v, want untouched", in, err)
			continue
		}
		if want := (Expansion{URL: in, Ref: "r", Subdir: "s"}); got != want {
			t.Errorf("ExpandAdd(%q) = %+v, want untouched %+v", in, got, want)
		}
	}
}

func TestExpandAdd_ExistingLocalPathWinsOverShorthand(t *testing.T) {
	got, err := ExpandAdd("owner/repo", "", "", func(p string) bool { return p == "owner/repo" })
	if err != nil || got.Expanded || got.URL != "owner/repo" {
		t.Fatalf("an existing local path must not be expanded: %+v, %v", got, err)
	}
}

// Links that try to smuggle something in are refused outright: the link
// form is recognised, so returning it untouched would hand git a page URL.
func TestExpandAdd_RefusesHostileLinks(t *testing.T) {
	for in, why := range map[string]string{
		"https://github.com/owner/repo/tree/-upload-pack/x":                     "'-'",
		"https://github.com/owner/repo/tree/main/-x":                            "'-'",
		"https://github.com/owner/repo/tree/main/../../etc":                     "'..'",
		"https://github.com/owner/repo/tree/main/%2e%2e/%2e%2e":                 "'..'",
		"https://github.com/owner/repo/tree/%2e%2e/x":                           "'..'",
		"https://github.com/owner/repo/tree/main/a%2Fb":                         "slash",
		"https://github.com/owner/repo/tree/main/a%5Cb":                         "slash",
		"https://github.com/owner/repo/tree/main/a%0Ab":                         "control",
		"https://github.com/owner/repo/tree/main%09x/s":                         "control",
		"https://github.com/owner/repo/tree/main/a%20b":                         "whitespace",
		"https://github.com/owner/repo/tree/main/a%zz":                          "not a valid URL",
		"https://github.com/owner/repo/tree/main//x":                            "empty",
		"https://github.com/-owner/repo/tree/main/x":                            "owner",
		"https://github.com/owner/.repo/tree/main/x":                            "repository",
		"https://user:tok@github.com/owner/repo/tree/main/x":                    "credentials",
		"https://tok@gitlab.com/g/repo/-/tree/main/x":                           "credentials",
		"https://gitlab.com/repo/-/tree/main/x":                                 "group",
		"https://gitlab.com/g/-repo/-/tree/main/x":                              "'-'",
		"https://gitlab.com/g/.repo/-/tree/main/x":                              "repository",
		"https://gitlab.com/g/repo/-/tree/main/%2e%2e":                          "'..'",
		"https://github.com/owner/repo/tree/main/x/" + strings.Repeat("a", 300): "long",
	} {
		got, err := ExpandAdd(in, "", "", noLocalPaths)
		if err == nil {
			t.Errorf("ExpandAdd(%q) = %+v, want refused", in, got)
			continue
		}
		if !strings.Contains(err.Error(), why) || !strings.Contains(err.Error(), "refused link") {
			t.Errorf("ExpandAdd(%q) error %q should say 'refused link' and %q", in, err, why)
		}
		if why == "credentials" && strings.Contains(err.Error(), "tok") {
			t.Errorf("ExpandAdd(%q) error repeats the credential: %q", in, err)
		}
	}
}

// A lock or bundle must already hold plain URLs: only 'source add' expands.
func TestLock_ShorthandURLIsStillRefused(t *testing.T) {
	m := newManager(t)
	lock := "sources:\n  - name: team\n    url: owner/repo\n    commit: " + strings.Repeat("a", 40) + "\n"
	if err := os.WriteFile(filepath.Join(m.Store.Root, LockFile), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PlanUpdate(context.Background(), "team"); err == nil || !strings.Contains(err.Error(), "refused URL") {
		t.Errorf("a lock with url owner/repo must be refused, got %v", err)
	}
}

func TestExplainLinkRef_AddsHintOnlyWhenTheLinksRefIsMissing(t *testing.T) {
	gitErr := errorString("git clone --quiet --branch=feature -- https://github.com/o/r dir: exit status 128: warning: Could not find remote branch feature to clone.\nfatal: Remote branch feature not found in upstream origin")
	link := Expansion{URL: "https://github.com/o/r", Ref: "feature", Subdir: "x/skills", Expanded: true, RefFromLink: true}

	err := ExplainLinkRef(gitErr, link)
	for _, want := range []string{"Remote branch feature not found", "--ref", "--subdir", `"feature"`} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("hint %q lacks %q", err, want)
		}
	}
	if got := ExplainLinkRef(gitErr, Expansion{URL: link.URL, Ref: "feature"}); got != gitErr {
		t.Errorf("a ref passed with --ref needs no link hint: %v", got)
	}
	other := errorString("git clone: exit status 128: fatal: repository not found")
	if got := ExplainLinkRef(other, link); got != other {
		t.Errorf("other failures are returned as they are: %v", got)
	}
	if ExplainLinkRef(nil, link) != nil {
		t.Error("nil stays nil")
	}
}

type errorString string

func (e errorString) Error() string { return string(e) }

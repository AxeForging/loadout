package source

import (
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

// authFailures are what git prints when an https remote wants credentials
// it doesn't have (GIT_TERMINAL_PROMPT=0 turns the prompt into an error).
var authFailures = []string{
	"authentication failed",
	"could not read username",
	"could not read password",
	"terminal prompts disabled",
	"invalid username or password",
	"the requested url returned error: 401",
	"the requested url returned error: 403",
}

// IsAuthFailure reports whether git's error output is an authentication
// failure on the smart-http endpoint.
func IsAuthFailure(msg string) bool {
	l := strings.ToLower(msg)
	for _, s := range authFailures {
		if strings.Contains(l, s) {
			return true
		}
	}
	return false
}

// authHint is the one line added to an authentication failure for an https
// source URL, or "" for any other URL. hasProgram says whether a program is
// on PATH: loadout only looks gh up, it never runs it or asks it for a token,
// and stores nothing.
func authHint(raw string, hasProgram func(string) bool) string {
	u, err := url.Parse(raw)
	if err != nil || !strings.EqualFold(u.Scheme, "https") || u.Hostname() == "" {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if host == "github.com" && hasProgram("gh") {
		return "hint: run `gh auth setup-git` once so git uses your gh login"
	}
	repo := strings.Trim(u.Path, "/")
	if repo != "" && !strings.HasSuffix(repo, ".git") {
		repo += ".git"
	}
	return fmt.Sprintf("hint: git has no credentials for %s: configure a git credential helper (see 'git help credentials') or use the ssh form of the URL (git@%s:%s)", host, host, repo)
}

func onPath(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

// withAuthHint appends authHint's line to a git error that is an
// authentication failure for url; any other error is returned as it is.
func withAuthHint(err error, url string) error {
	if err == nil || !IsAuthFailure(err.Error()) {
		return err
	}
	hint := authHint(url, onPath)
	if hint == "" {
		return err
	}
	return fmt.Errorf("%w\n%s", err, hint)
}

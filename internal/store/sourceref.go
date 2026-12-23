package store

import (
	"fmt"
	"net"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/AxeForging/loadout/internal/domain"
)

// SourceURLForms lists the source URL forms loadout hands to git. Everything
// else is refused before git runs: a URL is data from a lock file a team or a
// bundle shares, so it must never be read by git as an option ("-…") or pick
// a transport that runs commands ("ext::", "fd::", other "<helper>::").
const SourceURLForms = "https://host/path, ssh://[user@]host/path, [user@]host:path, http:// to loopback only, an absolute local path or file:///path"

// scpLike matches git's scp-like syntax ([user@]host:path): no slash before
// the colon, user and host never start with '-', path never starts with '-'
// or ':' (the latter would make "<host>::" a remote-helper transport).
var scpLike = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9._-]*@)?[A-Za-z0-9][A-Za-z0-9.-]*:[^:-]`)

// helperTransport matches git's "<transport>::<address>" remote-helper form.
var helperTransport = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*::`)

var commitHash = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

// ValidateSourceURL accepts only the forms in SourceURLForms. The error is
// one line naming what was refused and the accepted forms.
func ValidateSourceURL(raw string) error {
	if raw == "" {
		return fmt.Errorf("source URL is required")
	}
	if strings.HasPrefix(raw, "-") {
		return refusedURL(raw, "starts with '-' (git would read it as an option)")
	}
	if why := unsafeText(raw); why != "" {
		return refusedURL(raw, why)
	}
	if helperTransport.MatchString(raw) {
		return refusedURL(raw, "the <transport>:: form runs a git remote helper")
	}
	if scheme, _, ok := strings.Cut(raw, "://"); ok {
		return validateSchemeURL(raw, strings.ToLower(scheme))
	}
	if filepath.IsAbs(raw) {
		return nil
	}
	if scpLike.MatchString(raw) {
		return nil
	}
	return refusedURL(raw, "not an accepted URL form (use an absolute path for a local repository)")
}

func validateSchemeURL(raw, scheme string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return refusedURL(raw, "not a valid URL")
	}
	host := u.Hostname()
	// The URL is saved in sources.lock.yaml, which teams and bundles share: a
	// token in it would leak. Over http(s) any userinfo is a credential
	// (https://<token>@host); over ssh a bare user (git@) is fine, a password
	// is not.
	if _, hasPassword := u.User.Password(); hasPassword || (u.User != nil && scheme != "ssh") {
		u.User = nil // the message reaches terminals and logs: never repeat the secret
		return refusedURL(u.String(), "contains credentials, which would be saved in the shared lock file (use a git credential helper or the ssh form)")
	}
	switch scheme {
	case "https", "ssh":
		if host == "" || strings.HasPrefix(host, "-") {
			return refusedURL(raw, "missing or invalid host")
		}
		return nil
	case "http":
		if !isLoopback(host) {
			return refusedURL(raw, "http:// is plain text; use https:// (http:// is accepted for loopback hosts only)")
		}
		return nil
	case "file":
		if (u.Host != "" && u.Host != "localhost") || !path.IsAbs(u.Path) {
			return refusedURL(raw, "file:// needs an absolute path (file:///path)")
		}
		return nil
	default:
		return refusedURL(raw, scheme+":// is not an accepted transport")
	}
}

func isLoopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// IsLocalSourceURL reports whether a (valid) source URL names a repository on
// this machine's disk.
func IsLocalSourceURL(raw string) bool {
	return filepath.IsAbs(raw) || strings.HasPrefix(strings.ToLower(raw), "file://")
}

func refusedURL(raw, why string) error {
	return fmt.Errorf("refused URL %q: %s (accepted: %s)", raw, why, SourceURLForms)
}

// unsafeText names the first control or whitespace character in s, or "".
func unsafeText(s string) string {
	for _, r := range s {
		switch {
		case unicode.IsControl(r):
			return "contains a control character"
		case unicode.IsSpace(r):
			return "contains whitespace"
		}
	}
	return ""
}

// ValidateGitRef applies git check-ref-format's rules to a branch or tag name
// (empty means the remote default branch), and refuses a leading '-' and a full
// commit hash: git would follow whatever ref the source gave that name.
func ValidateGitRef(ref string) error {
	if ref == "" {
		return nil
	}
	if why := refProblem(ref); why != "" {
		return fmt.Errorf("refused ref %q: %s", ref, why)
	}
	if IsFullHash(ref) {
		return fmt.Errorf("refused ref %q: it is a commit hash, not a branch or tag", ref)
	}
	return nil
}

// refProblem names why ref is not a safe branch or tag name, or "".
func refProblem(ref string) string {
	why := unsafeText(ref)
	switch {
	case why != "":
	case strings.HasPrefix(ref, "-"):
		why = "starts with '-'"
	case ref == "@" || strings.Contains(ref, "@{"):
		why = "contains '@{' or is '@'"
	case strings.ContainsAny(ref, "~^:?*[\\"):
		why = `contains one of ~ ^ : ? * [ \`
	case strings.Contains(ref, ".."), strings.Contains(ref, "//"),
		strings.HasPrefix(ref, "/"), strings.HasSuffix(ref, "/"), strings.HasSuffix(ref, "."):
		why = "is not a valid branch or tag name"
	default:
		for _, part := range strings.Split(ref, "/") {
			if strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
				why = "is not a valid branch or tag name"
			}
		}
	}
	return why
}

// ValidateSourceRef checks every field of a source entry before any of it
// reaches git or the filesystem: the name (it names a cache directory), URL,
// ref, pinned commit and subdir. Errors name the source.
func ValidateSourceRef(r domain.SourceRef) error {
	err := validateSourceFields(r)
	if err != nil {
		return fmt.Errorf("source %q: %w", r.Name, err)
	}
	return nil
}

func validateSourceFields(r domain.SourceRef) error {
	if err := ValidateSourceURL(r.URL); err != nil {
		return err
	}
	if err := ValidateName(r.Name); err != nil {
		return fmt.Errorf("refused name: %w", err)
	}
	if err := ValidateGitRef(r.Ref); err != nil {
		return err
	}
	if r.Commit != "" && !commitHash.MatchString(r.Commit) {
		return fmt.Errorf("refused commit %q: not a full hex commit hash", r.Commit)
	}
	if r.Previous != "" && !commitHash.MatchString(r.Previous) {
		return fmt.Errorf("refused previous %q: not a full hex commit hash", r.Previous)
	}
	if r.HeldAt != "" {
		if err := ValidateRevision(r.HeldAt); err != nil {
			return fmt.Errorf("heldAt: %w", err)
		}
	}
	return validateSubdir(r.Subdir)
}

// commitPrefix is what a typed commit may look like: 4 to 64 lowercase or
// uppercase hex digits (a full hash or a prefix of one).
var commitPrefix = regexp.MustCompile(`^[0-9a-fA-F]{4,64}$`)

// IsCommitPrefix reports whether rev could name a commit by (a prefix of) its
// hash. Tags and branches with such names are still looked up first.
func IsCommitPrefix(rev string) bool { return commitPrefix.MatchString(rev) }

// IsFullHash reports whether rev is a whole commit hash, in either case.
func IsFullHash(rev string) bool { return commitHash.MatchString(strings.ToLower(rev)) }

// LooksLikeShortHash reports whether rev is most likely an abbreviated commit
// hash rather than a name: 7 or more hex digits, unless they are all letters
// ("facade") or start like a date ("20240115").
func LooksLikeShortHash(rev string) bool {
	return len(rev) >= 7 && IsCommitPrefix(rev) && !IsFullHash(rev) &&
		strings.ContainsAny(rev, "0123456789") && !dateRe.MatchString(rev)
}

var dateRe = regexp.MustCompile(`^(19|20)\d\d(0[1-9]|1[0-2])(0[1-9]|[12]\d|3[01])\d*$`)

// IsCommitHash reports whether s is a full hex commit hash (SHA-1 or SHA-256).
func IsCommitHash(s string) bool { return commitHash.MatchString(s) }

// ValidateRevision checks a revision typed by a person or read from a lock
// (a tag, a branch, or a commit hash or prefix) before it reaches git: it
// must be non-empty and follow the branch/tag name rules, which also refuse a
// leading '-', control characters, whitespace and git's revision syntax
// (~ ^ : @{ ..), so it can only ever name one ref or one commit.
func ValidateRevision(rev string) error {
	if rev == "" {
		return fmt.Errorf("revision is required (a tag, branch or commit)")
	}
	if len(rev) > 255 {
		return fmt.Errorf("refused revision %.20q…: longer than 255 characters", rev)
	}
	if why := refProblem(rev); why != "" {
		return fmt.Errorf("refused revision %q: %s", rev, why)
	}
	return nil
}

func validateSubdir(subdir string) error {
	if subdir == "" {
		return nil
	}
	why := unsafeText(subdir)
	clean := path.Clean(filepath.ToSlash(subdir))
	switch {
	case why != "":
	case strings.HasPrefix(subdir, "-"):
		why = "starts with '-'"
	case filepath.IsAbs(subdir) || path.IsAbs(clean):
		why = "must be relative to the repository"
	case clean == ".." || strings.HasPrefix(clean, "../"):
		why = "leaves the repository"
	}
	if why != "" {
		return fmt.Errorf("refused subdir %q: %s", subdir, why)
	}
	return nil
}

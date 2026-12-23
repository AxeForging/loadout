package safetext

import "strings"

// Word makes a value one word of a printed command, which can then be copied
// whatever a repo named its items. Every value that isn't loadout's own goes
// through it (TestCommands_AreSafeToCopy). One that starts with a dash would
// be read as an option, quoted or not: it is left for the person to fill in.
func Word(s string) string {
	if strings.HasPrefix(s, "-") {
		return "<name>"
	}
	return Quote(s)
}

// Quote quotes what a shell would take apart or act on. In a sentence it keeps
// a name from running when the sentence is copied with the command below it.
func Quote(s string) string {
	plain := func(r rune) bool {
		return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@,", r)
	}
	// zsh looks up a word that starts with =.
	if s != "" && s[0] != '=' && !strings.ContainsFunc(s, func(r rune) bool { return !plain(r) }) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

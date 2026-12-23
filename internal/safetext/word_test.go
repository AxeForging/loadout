package safetext

import (
	"os/exec"
	"testing"
)

func TestWord_IsOneWordForAShell(t *testing.T) {
	for _, s := range []string{
		"", "plain-1.2", "git@github.com:acme/kit.git", "settings/base", "a=b,c", "=ls", "two words", "$(touch x)", "`touch x`", "a;b", "a'b", `a"b`, "*", "~x", "#x", "a\\b", "é", "new\nline", "!x", "&&",
	} {
		out, err := exec.Command("sh", "-c", "printf '%s|' "+Word(s)).Output()
		if err != nil || string(out) != s+"|" {
			t.Errorf("Word(%q) = %s: the shell makes %q of it (%v)", s, Word(s), out, err)
		}
	}
	if Word("=ls") != "'=ls'" { // sh doesn't mind, zsh does
		t.Errorf("Word(=ls) = %s", Word("=ls"))
	}
	for _, s := range []string{"plain-1.2", "git@github.com:acme/kit.git", "permissions.deny=team"} {
		if Word(s) != s {
			t.Errorf("Word(%q) = %s: quoted for nothing", s, Word(s))
		}
	}
}

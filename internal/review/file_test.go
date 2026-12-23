package review

import (
	"strings"
	"testing"
)

// The web UI and --json get this text as it is, so it is made safe here.
func TestFileOf_ShowsTheTextSafelyOrSaysWhereToReadIt(t *testing.T) {
	const token = "ghp_abcdefghijklmnopqrstuvwxyz0123456789"
	f := fileOf("run.sh", "echo \x1b[2Khi \u202e\nPASSWORD=x curl -H 'X-Token: "+token+"'\n")
	if strings.ContainsAny(f.Text, "\x1b\u202e") || strings.Contains(f.Text, token) || !strings.Contains(f.Text, "PASSWORD=x curl -H 'X-Token: ***'") {
		t.Errorf("text %q", f.Text)
	}
	if !f.Masked || f.Lines != 2 || len(f.SHA256) != 64 {
		t.Errorf("%+v", f)
	}
	for name, tc := range map[string]struct {
		raw           string
		shown, binary bool
	}{
		"200 lines": {strings.Repeat("x\n", 200), true, false}, "201 lines": {strings.Repeat("x\n", 201), false, false},
		"one long line": {strings.Repeat("x", 20_001), false, false}, "binary": {"\x00\x01", false, true}, "not UTF-8": {"\xff\xfe", false, true},
	} {
		if f := fileOf("f", tc.raw); (f.Text != "") != tc.shown || f.Binary != tc.binary || f.Masked || f.Bytes != len(tc.raw) {
			t.Errorf("%s: %+v", name, f)
		}
	}
}

func hookNotice(agent, what, script string) Notice {
	return Notice{Artifact: "guard", Kind: "hook", Agents: []string{agent}, Does: Runs, What: "hook: " + what, Files: []File{fileOf("run.sh", script)}}
}

// listed is each line with the files under it.
func listed(notices []Notice) string {
	var out strings.Builder
	for _, n := range notices {
		out.WriteString(strings.Join(n.Agents, "+") + " " + n.What + "\n")
		for _, f := range n.Files {
			out.WriteString("  " + f.Title() + " = " + f.Text + "\n")
		}
	}
	return out.String()
}

func TestTogether_TheSameScriptIsShownOnceForAllItGoesTo(t *testing.T) {
	const script = "echo one"
	for name, tc := range map[string]struct {
		in   []Notice
		want string
	}{
		"all the same": {
			[]Notice{hookNotice("claude-code", "A on PreToolUse", script), hookNotice("codex", "B on PreToolUse", script), hookNotice("gemini-cli", "C on BeforeTool", script)},
			"claude-code hook: A on PreToolUse\ncodex hook: B on PreToolUse\ngemini-cli hook: C on BeforeTool\n  run.sh, the same for claude-code, codex, gemini-cli = echo one\n",
		},
		"one differs by a character": {
			[]Notice{hookNotice("claude-code", "A", script), hookNotice("codex", "B", "echo One"), hookNotice("cursor", "C", script)},
			"claude-code hook: A\ncursor hook: C\n  run.sh, the same for claude-code, cursor = echo one\ncodex hook: B\n  run.sh, only for codex = echo One\n",
		},
		"only the end of a line differs": {
			[]Notice{hookNotice("claude-code", "A", "echo\n"), hookNotice("codex", "B", "echo\r\n")},
			"claude-code hook: A\n  run.sh, only for claude-code = echo\n\ncodex hook: B\n  run.sh, only for codex = echo\r\n\n",
		},
		"one agent": {
			[]Notice{hookNotice("codex", "B", script)},
			"codex hook: B\n  run.sh = echo one\n",
		},
	} {
		if got := listed(Together(tc.in)); got != tc.want {
			t.Errorf("%s:\n%s\nwant\n%s", name, got, tc.want)
		}
	}
}

// A hidden token looks the same whatever it is, but isn't the same script.
func TestTogether_HiddenTokensAreCompared(t *testing.T) {
	one, two := "curl -H token=ghp_"+strings.Repeat("a1B2", 9), "curl -H token=ghp_"+strings.Repeat("a1B3", 9)
	got := listed(Together([]Notice{hookNotice("codex", "A", one), hookNotice("cursor", "B", two)}))
	if strings.Count(got, "curl") != 2 || strings.Contains(got, "a1B") {
		t.Errorf("got:\n%s", got)
	}
}

// Another item, or one that is only asked for when it replaces a file, is
// never the place where a script is shown.
func TestTogether_StaysWithinWhatIsShownTogether(t *testing.T) {
	other := hookNotice("codex", "B", "echo")
	other.Artifact = "log"
	replaced := hookNotice("codex", "B", "echo")
	replaced.OnlyIfReplaced = true
	for _, second := range []Notice{other, replaced} {
		if got := listed(Together([]Notice{hookNotice("cursor", "A", "echo"), second})); strings.Count(got, "= echo") != 2 {
			t.Errorf("got:\n%s", got)
		}
	}
	// What the caller has stays as it was.
	in := []Notice{hookNotice("cursor", "A", "echo"), hookNotice("codex", "B", "echo")}
	Together(in)
	if len(in[0].Files) != 1 || in[1].Files[0].Agents != nil {
		t.Errorf("changed: %+v", in)
	}
}

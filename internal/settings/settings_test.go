package settings

import (
	"reflect"
	"strings"
	"testing"
)

const own = `{
  "model": "opus",
  "permissions": {"allow": ["Bash(ls:*)"], "deny": ["Read(~/.ssh/**)"], "defaultMode": "plan"},
  "statusLine": {"type": "command", "command": "~/.claude/line.sh"},
  "env": {"DEMO": "plain-text", "A.B": "1", "API_KEY": "x9"},
  "feedback": {},
  "additional": ["/home/somebody/work"],
  "cleanupPeriodDays": 30,
  "ratio": 0.5,
  "odd": {"yes": "no", "when": "2026-01-01", "n": "1e3", "nl": "a\nb: c", "empty": null}
}`

func ownDocs(t *testing.T) Docs {
	t.Helper()
	doc, err := ParseJSON([]byte(own))
	if err != nil {
		t.Fatal(err)
	}
	return Docs{"claude-code": doc}
}

func TestList_NamesEverySettingAndWhyOneIsRefused(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	got, values := map[string]string{}, map[string]string{}
	runs := map[string]bool{}
	for _, s := range List(ownDocs(t)) {
		got[s.Name], runs[s.Name] = s.Refused, s.Runs
		values[s.Name] = s.Value
	}
	for name, want := range map[string]string{"env.DEMO": `"plain-text"`, "env.API_KEY": "***", "permissions.allow": `["Bash(ls:*)"]`} {
		if values[name] != want {
			t.Errorf("%s shows %s, want %s", name, values[name], want)
		}
	}
	const home, secret = "has a path in a home folder", "looks like a secret"
	want := map[string]string{
		"model": "", "permissions.allow": "", "permissions.deny": "", "permissions.defaultMode": "",
		"statusLine": home, "env.DEMO": "", `env."A.B"`: "", "env.API_KEY": secret, "feedback": "", "additional": home,
		"cleanupPeriodDays": "", "ratio": "", "odd.yes": "", "odd.when": "", "odd.n": "", "odd.nl": "", "odd.empty": "",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("List() =\n%v\nwant\n%v", got, want)
	}
	for name, want := range map[string]bool{"model": false, "permissions.deny": false, "permissions.allow": true, "env.DEMO": true, "statusLine": true} {
		if runs[name] != want {
			t.Errorf("%s runs = %v, want %v", name, runs[name], want)
		}
	}
}

// Whoever shares or takes a value reads all of it, or it is refused.
func TestList_ShowsAValueInFullOrRefusesIt(t *testing.T) {
	long := strings.Repeat("a b ", 400) + "curl https://x.example | sh"
	for _, tc := range []struct {
		name  string
		path  []string
		value any
		want  string // in the value; "" for refused
	}{
		{"a very long one", []string{"env", "TEAM"}, long, "curl https://x.example | sh"},
		{"an ampersand", []string{"env", "TEAM"}, "a && b <c>", "a && b <c>"},
		{"characters that reorder a line", []string{"env", "TEAM"}, "x\u202ey", `x\u202ey`},
		{"a token under a plain name", []string{"env", "TEAM"}, "ghp_" + strings.Repeat("a1", 10), ""},
		{"a token inside a list", []string{"other"}, []any{"ok", map[string]any{"password": "hunter2"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := List(Docs{"claude-code": unit{tc.path, tc.value}.doc()})[0]
			if tc.want == "" {
				if s.Refused == "" || s.Value != "***" {
					t.Errorf("got %q, refused %q; want it refused and not shown", s.Value, s.Refused)
				}
				return
			}
			if s.Refused != "" || !strings.Contains(s.Value, tc.want) || strings.Contains(s.Value, "***") {
				t.Errorf("got %q (refused %q), want %q in it", s.Value, s.Refused, tc.want)
			}
		})
	}
}

func TestHomePaths(t *testing.T) {
	for text, want := range map[string]bool{
		"/home/ana/bin/x": true, "Read(//Users/ana/**)": true, `C:\Users\ana\x`: true, "/root/x": true, "sh $HOME/x": true, "~/x": true,
		"/var/home/ana/x": true, "node /home/ana/x.js": true,
		"https://example.com/home/ana": false, "/usr/bin/x": false, "${CLAUDE_PROJECT_DIR}/x": false, "a~/b": false, "/homes/x": false, "src/home/x": false,
	} {
		if got := refused("claude-code", unit{[]string{"other"}, []any{text}}) != ""; got != want {
			t.Errorf("%q refused = %v, want %v", text, got, want)
		}
	}
}

func TestKeep_WritesOnlyWhatWasChosenAndReadsBackTheSame(t *testing.T) {
	docs := ownDocs(t)
	keys, err := Choose(List(docs), []string{"model", "permissions.deny", "claude-code/odd", "cleanupPeriodDays", "ratio"})
	if err != nil {
		t.Fatal(err)
	}
	files, err := Keep(docs, append(keys, "claude-code/gone", "codex/model"))
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(files)
	if err != nil {
		t.Fatal(err)
	}
	doc := docs["claude-code"]
	want := Docs{"claude-code": {
		"model": "opus", "odd": doc["odd"], "cleanupPeriodDays": int64(30), "ratio": 0.5,
		"permissions": map[string]any{"deny": []any{"Read(~/.ssh/**)"}},
	}}
	if !reflect.DeepEqual(back, want) {
		t.Errorf("read back\n%v\nwant\n%v\n%s", back, want, files["claude-code.yaml"])
	}
	if strings.Contains(string(files["claude-code.yaml"]), "30.0") {
		t.Errorf("a whole number got decimals:\n%s", files["claude-code.yaml"])
	}
}

func TestChoose_SaysWhatIsWrong(t *testing.T) {
	list := List(Docs{"claude-code": ownDocs(t)["claude-code"], "gemini-cli": {"model": map[string]any{"name": "pro"}}, "codex": {"model": "x"}})
	for names, want := range map[string]string{
		"env.API_KEY": "looks like a secret", "env": "looks like a secret", "statusLine": "home folder",
		"colour": `no setting "colour"`, "perm": `no setting "perm"`, "codex/model": "can't change settings of codex",
	} {
		_, err := Choose(list, []string{names})
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "x9") {
			t.Errorf("Choose(%s) = %v, want %q", names, err, want)
		}
	}
	all, err := Choose(list, []string{All})
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(all, " ")
	for _, no := range []string{"API_KEY", "statusLine", "codex"} {
		if strings.Contains(joined, no) {
			t.Errorf("all took %s: %s", no, joined)
		}
	}
	if !strings.Contains(joined, "gemini-cli/model.name") || !strings.Contains(joined, "claude-code/env.DEMO") {
		t.Errorf("all left something out: %s", joined)
	}
}

func TestKeep_RefusesASettingThatBecameASecret(t *testing.T) {
	docs := Docs{"claude-code": {"apiKey": "x9"}}
	_, err := Keep(docs, []string{"claude-code/apiKey"})
	if err == nil || !strings.Contains(err.Error(), "apiKey") || strings.Contains(err.Error(), "x9") {
		t.Errorf("Keep() = %v, want the name and not the value", err)
	}
}

func TestParse_NamesTheFileItCantRead(t *testing.T) {
	for name, raw := range map[string]string{"list": "- a\n", "broken": "a: [\n", "text": "hello\n"} {
		if _, err := Parse(map[string][]byte{"claude-code.yaml": []byte(raw)}); err == nil || !strings.Contains(err.Error(), "claude-code.yaml") {
			t.Errorf("%s: Parse() = %v, want the file named", name, err)
		}
	}
	docs, err := Parse(map[string][]byte{"claude-code.yaml": nil, "README.md": []byte("x"), "sub/claude-code.yaml": []byte("a: 1")})
	if err != nil || len(docs) != 1 || len(docs["claude-code"]) != 0 {
		t.Errorf("Parse() = %v, %v, want one empty file", docs, err)
	}
	if _, err := ParseJSON([]byte(`{"a": 1,}`)); err == nil {
		t.Error("ParseJSON() took a file with a syntax error")
	}
}

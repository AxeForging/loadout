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

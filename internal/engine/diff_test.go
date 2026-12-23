package engine

import (
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/adapter"
)

func TestChangesDiff_MasksSecretsAndSaysWhatIsMissing(t *testing.T) {
	it := Item{
		Merge:   adapter.MergeJSON,
		Current: []byte(`{"a":1,"mcpServers":{"x":{"command":"old","args":["--token","hush-one"],"env":{"DB_PASSWORD":"hush-two","MODE":"fast"}}}}`),
		Desired: []byte(`{"a":1,"mcpServers":{"x":{"command":"new","args":["-v","--token","${T}"],"env":{"DB_PASSWORD":"${P}","MODE":"slow"}}}}`),
	}
	diff, err := ChangesDiff(it)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(diff, "hush") {
		t.Errorf("a secret is shown:\n%s", diff)
	}
	for _, want := range []string{`-      "command": "old"`, `+      "command": "new"`, `"${T}"`, `+        "DB_PASSWORD": "${P}"`, `-        "MODE": "fast"`, `"…": "1 more, not shown"`} {
		if !strings.Contains(diff, want) {
			t.Errorf("the diff lacks %s:\n%s", want, diff)
		}
	}
}

func TestChangesDiff_NeverLooksEmptyWhenSomethingChanges(t *testing.T) {
	for name, c := range map[string][2]string{
		"only a secret":  {`{"DB_PASSWORD":"one"}`, `{"DB_PASSWORD":"two"}`},
		"only the order": {`{"list":["a","b"]}`, `{"list":["b","a"]}`},
		"another type":   {`{"k":["a"]}`, `{"k":{"a":1}}`},
		"new file":       {``, `{"k":1}`},
	} {
		diff, err := ChangesDiff(Item{Merge: adapter.MergeJSON, Current: []byte(c[0]), Desired: []byte(c[1])})
		if err != nil || !strings.Contains(diff, "\n+") {
			t.Errorf("%s: %v\n%s", name, err, diff)
		}
	}
}

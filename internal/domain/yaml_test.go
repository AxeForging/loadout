package domain

import (
	"fmt"
	"strings"
	"testing"
)

func TestYAML_RefusesAliasesThatGrowOutOfHand(t *testing.T) {
	chain := func(levels int) string {
		var b strings.Builder
		b.WriteString("a0: &a0 [x, x, x, x, x, x, x, x, x]\n")
		for i := 1; i <= levels; i++ {
			fmt.Fprintf(&b, "a%d: &a%d [%s]\n", i, i, strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 9), ", "))
		}
		return b.String()
	}
	long := "big: &big " + strings.Repeat("x", 100_000) + "\nall: [" + strings.Repeat("*big, ", 50) + "]\n"
	for name, tc := range map[string]struct{ doc, want string }{
		"chain":           {chain(6), "far more text"}, // some 28 MB written out; never reached
		"one long text":   {long, "far more text"},
		"itself":          {"a: &a [*a]\n", "for itself"},
		"honest reuse":    {"base: &base {command: npx, args: [a, b]}\none: *base\ntwo:\n  <<: *base\n  command: uvx\n", ""},
		"short chain":     {chain(2), ""},
		"signs in a text": {"allow: ['Bash(a && b *)']\nnote: a & b * c\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			var v any
			_, jsonErr := YAMLToJSON([]byte(tc.doc))
			for _, err := range []error{UnmarshalYAML([]byte(tc.doc), &v), jsonErr} {
				if tc.want == "" && err != nil {
					t.Errorf("refused: %v", err)
				}
				if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
					t.Errorf("got %v, want %q", err, tc.want)
				}
			}
		})
	}
}

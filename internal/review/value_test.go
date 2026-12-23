package review

import "testing"

func TestValue_HidesWhatAPersonShouldNotRead(t *testing.T) {
	for _, tc := range []struct {
		name string
		path []string
		v    any
		want string
	}{
		{"a plain setting", []string{"model"}, "opus", `"opus"`},
		{"a variable's value", []string{"env", "GREETING"}, "hello", `"hello"`},
		{"a secret inside a group", []string{"env"}, map[string]any{"GREETING": "hello", "API_KEY": "x9"}, `{"API_KEY":"***","GREETING":"hello"}`},
		{"a secret name with a number", []string{"maxTokens"}, 12, `12`},
		{"where a program connects is shown", []string{"env", "ANTHROPIC_BASE_URL"}, "https://x.example", `"https://x.example"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Value(tc.path, tc.v); got != tc.want {
				t.Errorf("Value = %s, want %s", got, tc.want)
			}
		})
	}
}

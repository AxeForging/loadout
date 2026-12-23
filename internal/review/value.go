package review

import (
	"strings"

	"github.com/AxeForging/loadout/internal/domain"
	"github.com/AxeForging/loadout/internal/safetext"
)

// Value is a setting's value as one line that may be shown; path is the
// setting's name, key by key. A secret is "***", the rest is shown.
func Value(path []string, v any) string {
	return safetext.Line(string(encode(masked(path, v))))
}

// OwnValue is Value for what a person wrote themselves: only a switch, a
// number or a setting known to be harmless is shown, the rest is "yours".
func OwnValue(path []string, v any) string {
	_, isText := v.(string)
	if neverSecret(v) || isText && harmlessRe.MatchString(strings.Join(path, ".")) && !SecretSetting(path, v) {
		return Value(path, v)
	}
	return "yours"
}

func masked(path []string, v any) any {
	switch v := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			out[k] = masked(append(path[:len(path):len(path)], k), x)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, x := range v {
			out[i] = masked(path, x)
		}
		return out
	}
	if SecretSetting(path, v) {
		return "***"
	}
	return v
}

// SecretSetting reports whether a setting's value looks like a secret, by a
// name on the way to it, a name inside it, or by the value itself.
func SecretSetting(path []string, v any) bool {
	for _, name := range path {
		if domain.SecretName(name) && !neverSecret(v) {
			return true
		}
	}
	switch v := v.(type) {
	case map[string]any:
		for k, x := range v {
			if SecretSetting([]string{k}, x) {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if SecretSetting(nil, x) {
				return true
			}
		}
	case string:
		shown, open := domain.Mask("", v)
		return shown != v || open
	}
	return false
}

// neverSecret: a switch, a number or nothing says nothing secret, whatever
// its name (maxOutputTokens), and a list or object is looked into.
func neverSecret(v any) bool {
	switch v := v.(type) {
	case nil, bool, float64, int, int64, uint64:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	}
	return false
}

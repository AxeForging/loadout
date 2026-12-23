package safetext

import "testing"

func TestLineAndText(t *testing.T) {
	for name, c := range map[string]struct{ in, line, text string }{
		"empty":                 {"", "", ""},
		"ordinary":              {"feat: café — naïve ✓", "feat: café — naïve ✓", "feat: café — naïve ✓"},
		"joined emoji":          {"👩‍💻", "👩‍💻", "👩‍💻"},
		"right-to-left letters": {"שלום", "שלום", "שלום"},
		"escape sequence":       {"a\x1b[2Kb", `a\x1b[2Kb`, `a\x1b[2Kb`},
		"8-bit CSI":             {"\u009b2K", `\x9b2K`, `\x9b2K`},
		"stray CSI byte":        {"\x9b2K", `\x9b2K`, `\x9b2K`},
		"null, bell, delete":    {"\x00\a\x7f", `\x00\x07\x7f`, `\x00\x07\x7f`},
		"bidi overrides":        {"\u202a\u202b\u202c\u202d\u202e", `\u202a\u202b\u202c\u202d\u202e`, `\u202a\u202b\u202c\u202d\u202e`},
		"bidi isolates":         {"\u2066\u2067\u2068\u2069", `\u2066\u2067\u2068\u2069`, `\u2066\u2067\u2068\u2069`},
		"bidi marks":            {"\u200e\u200f\u061c", `\u200e\u200f\u061c`, `\u200e\u200f\u061c`},
		"heart and keycap":      {"\u2764\ufe0f 1\ufe0f\u20e3 \u2696\ufe0f", "\u2764\ufe0f 1\ufe0f\u20e3 \u2696\ufe0f", "\u2764\ufe0f 1\ufe0f\u20e3 \u2696\ufe0f"},
		"zero width":            {"a\u200bb\u200cc\u200dd\ufeffe\u2060", `a\u200bb\u200cc\u200dd\ufeffe\u2060`, `a\u200bb\u200cc\u200dd\ufeffe\u2060`},
		"soft hyphen":           {"a\u00adb", `a\u00adb`, `a\u00adb`},
		"line separators":       {"a\u2028b\u2029", `a\u2028b\u2029`, `a\u2028b\u2029`},
		"blank letters":         {"\u3164\u2800", `\u3164\u2800`, `\u3164\u2800`},
		"tags and selectors":    {"a\U000e0041\ufe00\U000e0101", `a\ue0041\ufe00\ue0101`, `a\ue0041\ufe00\ue0101`},
		"joiner after a letter": {"x\u200d\U0001f4bb", "x\\u200d\U0001f4bb", "x\\u200d\U0001f4bb"},
		"real replacement char": {"\ufffd", "\ufffd", "\ufffd"},
		"newline and tab":       {"a\n\tb", `a\x0a\x09b`, "a\n\tb"},
		"CRLF":                  {"a\r\nb", `a\x0d\x0ab`, "a\r\nb"},
		"lone CR":               {"a\rb", `a\x0db`, `a\x0db`},
		"CR at the end":         {"a\r", `a\x0d`, `a\x0d`},
		"CR CR LF":              {"a\r\r\n", `a\x0d\x0d\x0a`, "a\\x0d\r\n"},
	} {
		if got := Line(c.in); got != c.line {
			t.Errorf("%s: Line = %q, want %q", name, got, c.line)
		}
		if got := Text(c.in); got != c.text {
			t.Errorf("%s: Text = %q, want %q", name, got, c.text)
		}
	}
}

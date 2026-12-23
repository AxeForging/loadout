// Package safetext makes text loadout didn't write (a source's names, tags,
// commit subjects and files, a shared lock) safe to print in a terminal: it
// can't move the cursor, erase or recolour lines, or reorder what is shown
// before a question. The characters stay visible as escapes (\x1b, \u202e).
package safetext

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Line cleans a value printed inside one line; a newline or tab in it is
// escaped too, so it can't start a line or a column of its own.
func Line(s string) string { return clean(s, false) }

// Text cleans text with lines of its own, such as a diff or an error:
// newlines (also as \r\n) and tabs stay.
func Text(s string) string { return clean(s, true) }

// invisible reports characters that take no room or look like nothing: text
// can hide in them, or behind them.
func invisible(r rune) bool {
	switch r {
	case '\u034f', '\u115f', '\u1160', '\u17b4', '\u17b5', '\u2800', '\u3164', '\uffa0': // blank letters
		return true
	}
	return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Variation_Selector)
}

// joinsEmoji: the two invisible characters that make one emoji out of others
// are part of what is seen when they are where they belong.
func joinsEmoji(s string, i, size int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	after, _ := utf8.DecodeRuneInString(s[i+size:])
	switch s[i : i+size] {
	case "\ufe0f", "\ufe0e":
		return unicode.In(before, unicode.So, unicode.Sm, unicode.Po, unicode.Nd)
	case "\u200d":
		return unicode.In(before, unicode.So, unicode.Sk, unicode.Variation_Selector) && unicode.Is(unicode.So, after)
	}
	return false
}

func clean(s string, multiline bool) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == utf8.RuneError && size == 1:
			// Not UTF-8: a terminal may still act on the byte (0x9b is CSI).
			fmt.Fprintf(&b, `\x%02x`, s[i])
		case multiline && (r == '\n' || r == '\t' || strings.HasPrefix(s[i:], "\r\n")):
			b.WriteRune(r)
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case invisible(r) && !joinsEmoji(s, i, size):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
		i += size
	}
	return b.String()
}

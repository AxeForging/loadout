package cli

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"text/tabwriter"
	"unicode"

	"github.com/AxeForging/loadout/internal/safetext"
)

// This file is the only way to the terminal (TestOutput_HasOneWayOut): what a
// source, a bundle, a store or an agent's file says is cleaned here, so a new
// message can't forget it. Formats are ours and printed as they are.

// multiline marks an argument that has lines of its own (a diff, a draft).
type multiline string

// say prints to stdout.
func say(format string, args ...any) { sayTo(os.Stdout, format, args...) }

// warn prints to stderr.
func warn(format string, args ...any) { sayTo(os.Stderr, format, args...) }

// sayTo is say for a writer (a table).
func sayTo(w io.Writer, format string, args ...any) {
	clean := make([]any, len(args))
	for i, a := range args {
		clean[i] = cleanArg(a)
	}
	_, _ = fmt.Fprintf(w, format, clean...)
}

func cleanArg(a any) any {
	switch v := a.(type) {
	case multiline:
		return safetext.Text(string(v))
	case error: // set in, so its further lines can't pass for ours
		return strings.ReplaceAll(safetext.Text(v.Error()), "\n", "\n    ")
	}
	switch v := reflect.ValueOf(a); v.Kind() {
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64:
		return a
	case reflect.String:
		return safetext.Line(v.String())
	}
	return safetext.Line(fmt.Sprint(a))
}

// atTerminal reports whether a person, not a pipe or a file, gets stdout.
func atTerminal() bool {
	info, err := os.Stdout.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

// table lines up tab-separated columns on stdout; fill it with sayTo.
func table() *tabwriter.Writer { return tabwriter.NewWriter(os.Stdout, 2, 4, 2, ' ', 0) }

// writeJSON prints a --json document on stdout.
func writeJSON(doc any) error { return writeJSONTo(os.Stdout, doc) }

// writeJSONTo escapes the characters a terminal acts on that encoding/json
// leaves as they are. The document means the same.
func writeJSONTo(w io.Writer, doc any) error {
	var raw bytes.Buffer
	enc := json.NewEncoder(&raw)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	var out strings.Builder
	for _, r := range raw.String() {
		if r != '\n' && (unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)) {
			fmt.Fprintf(&out, `\u%04x`, r)
		} else {
			out.WriteRune(r)
		}
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// stdin is shared: a reader of its own per question would swallow the answers
// to the next ones when they are piped in.
var stdin = bufio.NewReader(os.Stdin)

// ask puts a y/N question on stdin; anything but a yes is a no.
func ask(format string, args ...any) bool {
	say(format+" [y/N]: ", args...)
	answer, err := stdin.ReadString('\n')
	if err != nil {
		return false
	}
	answer = strings.ToLower(strings.TrimSpace(answer))
	return answer == "y" || answer == "yes"
}

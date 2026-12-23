package domain

import (
	"regexp"
	"strconv"
	"strings"
)

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_@/-]+$`)

// KeyName is how a setting is named everywhere: its keys joined with dots, an
// odd one in quotes (env."A.B").
func KeyName(keys []string) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		if names[i] = k; !plainKey.MatchString(k) {
			names[i] = strconv.Quote(k)
		}
	}
	return strings.Join(names, ".")
}

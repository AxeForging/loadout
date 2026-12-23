//go:build integration

package integration

import (
	"strconv"
	"strings"
	"testing"
)

// TestUntrustedPaths_NothingIsWrittenBeforeTheQuestion: a flat config used to
// be unpacked outside its temp folder while planning, whatever the answer.
func TestUntrustedPaths_NothingIsWrittenBeforeTheQuestion(t *testing.T) {
	v := newVictim(t)
	v.refusal(t, []string{`"helper"`, "refused path"}, func() (string, error) {
		return v.run("n\n", "bundle", "import", skillAt("helper", "../../.claude").flat(t))
	})
}

func TestUntrustedPaths_FlatFileNamesStayInsideTheArtifact(t *testing.T) {
	t.Parallel()
	for _, entrance := range []string{"flat yaml", "web paste"} {
		for name, key := range map[string]string{
			"empty": "", "dot": ".", "parent": "..", "escape": "../../../../../.claude/settings.json", "dips out": "a/../../b",
			"dips inside": "a/../b", "absolute": "/etc/x", "windows drive": `C:\x`, "backslash": `..\..\x`,
			"trailing slash": "a/", "NUL": "a\x00", "newline": "a\nb", "git folder": ".git/config", "very long": strings.Repeat("a", 256),
		} {
			t.Run(entrance+"/"+name, func(t *testing.T) {
				v := newVictim(t)
				b := fakeBundle{artifacts: []fakeArtifact{{ID: "helper", Kind: "skill", Path: "skills/helper", Files: map[string]string{"SKILL.md": "x", key: "y"}}}}
				v.refusal(t, []string{`"helper"`, strconv.Quote(key), "refused file name"}, func() (string, error) {
					return entrances[entrance](t, v, b)
				})
			})
		}
	}
}

func TestUntrustedPaths_FlatProfileNamesStayInsideProfiles(t *testing.T) {
	t.Parallel()
	for _, entrance := range []string{"flat yaml", "web paste"} {
		for name, profile := range map[string]string{
			"empty": "", "parent": "..", "escape": "../../../planted", "nested": "a/b", "absolute": "/planted",
			"backslash": `..\x`, "NUL": "a\x00", "very long": strings.Repeat("a", 300),
		} {
			t.Run(entrance+"/"+name, func(t *testing.T) {
				v := newVictim(t)
				v.refusal(t, []string{strconv.Quote(profile), "refused profile name"}, func() (string, error) {
					return entrances[entrance](t, v, fakeBundle{profiles: []string{"fine", profile}})
				})
			})
		}
	}
}

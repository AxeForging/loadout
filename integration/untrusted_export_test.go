//go:build integration

package integration

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestUntrustedPaths_ExportedProfileNameIsOneName: the name of a profile to
// export was joined into a path to read and a path to write, unchecked.
func TestUntrustedPaths_ExportedProfileNameIsOneName(t *testing.T) {
	t.Parallel()
	names := map[string]string{
		"escape": "../../../../../private", "parent": "..", "nested": "a/b", "absolute": "/private", "backslash": `..\private`,
	}
	for name, profile := range names {
		for format, args := range map[string][]string{"folder": {}, "archive": {"--archive"}, "flat": {"--flat"}} {
			t.Run(name+"/"+format, func(t *testing.T) {
				v := newVictim(t)
				v.write(t, "private.yaml", "toolchain.docker: true\n")
				// Deep enough that a write outside the destination lands in the home.
				out := filepath.Join(v.home, "a", "b", "c", "d", "e", "out")
				v.write(t, "a/b/c/d/e/keep", "")
				before := v.everything(t)
				msg, err := v.run("", append([]string{"bundle", "export", "--out", out, "--profiles", profile}, args...)...)
				if err == nil || !strings.Contains(msg, strconv.Quote(profile)) || !strings.Contains(msg, "refused profile name") {
					t.Errorf("want a refusal naming it, got %v:\n%s", err, msg)
				}
				for _, c := range changes(before, v.everything(t)) {
					t.Errorf("a refused export: %s", c)
				}
			})
		}
		for _, url := range []string{"/api/bundle/export", "/api/bundle/export/flat"} {
			t.Run(name+"/web "+url, func(t *testing.T) {
				v := newVictim(t)
				v.write(t, "private.yaml", "toolchain.docker: true\n")
				before := v.everything(t)
				s := v.serve(t)
				code, raw := s.post(url, "application/json", []byte(asJSON(t, map[string]any{"profileNames": []string{profile}})))
				var msg struct{ Error string }
				_ = json.Unmarshal([]byte(raw), &msg)
				if code != http.StatusBadRequest || !strings.Contains(msg.Error, "refused profile name") {
					t.Errorf("HTTP %d: %.200s", code, raw)
				}
				for _, c := range changes(before, v.everything(t)) {
					t.Errorf("a refused export: %s", c)
				}
			})
		}
	}
}

// The default file name of an export comes from the store's name, which a
// shared store picks: it must stay in the current folder.
func TestUntrustedPaths_DefaultExportNameStaysHere(t *testing.T) {
	for format, args := range map[string][]string{"folder": {}, "archive": {"--archive"}, "flat": {"--flat"}} {
		t.Run(format, func(t *testing.T) {
			v := newVictim(t)
			v.write(t, "work/here/keep", "")
			v.write(t, ".local/share/loadout/store/loadout.yaml",
				asJSON(t, map[string]any{"apiVersion": "loadout/v1", "name": `../up\x`, "artifacts": []string{}}))
			before := v.everything(t)
			if out, err := v.runIn(filepath.Join(v.home, "work", "here"), "", "", append([]string{"bundle", "export"}, args...)...); err != nil {
				t.Fatalf("export: %v\n%s", err, out)
			}
			made := changes(before, v.everything(t))
			if len(made) == 0 {
				t.Error("nothing was exported")
			}
			for _, c := range made {
				if !strings.HasPrefix(c, "created work/here/") {
					t.Errorf("export wrote elsewhere: %s", c)
				}
			}
		})
	}
}

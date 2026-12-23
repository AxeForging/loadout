//go:build integration

package integration

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime/multipart"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// A store manifest and a bundle are data other people write. These tests feed
// hostile IDs, paths, file names and links to the real binary and require the
// EFFECT of a refusal: the whole throwaway home, temp folder included, is
// exactly what it was before.

// victim is a machine with things worth losing: a store with an edited skill,
// a document, a private key and a hand-written skill in the agent home.
type victim struct {
	*env
}

const editedSkill = "---\nname: mine\ndescription: mine\n---\nMY PRECIOUS EDIT\n"

func newVictim(t *testing.T) victim {
	t.Helper()
	v := victim{newEnv(t)}
	v.setenv("TMPDIR", filepath.Join(v.home, "tmp"))
	v.write(t, "tmp/keep", "")
	v.write(t, "Documents/thesis.txt", "thesis")
	v.write(t, "Documents/x/SKILL.md", "not a store folder")
	v.write(t, ".ssh/id_rsa", "PRIVATEKEY")
	v.write(t, ".claude/skills/handmade/SKILL.md", "handmade")
	v.mustRun("init", "--name", "mine")
	v.mustRun("new", "skill", "mine")
	v.write(t, ".local/share/loadout/store/skills/mine/SKILL.md", editedSkill)
	return v
}

func (v victim) write(t *testing.T, rel, content string) {
	t.Helper()
	writeUnder(t, v.home, rel, content)
}

// writeUnder writes a file, given with slashes, and the folders it needs.
func writeUnder(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (v victim) read(rel string) string {
	raw, err := os.ReadFile(filepath.Join(v.home, filepath.FromSlash(rel)))
	if err != nil {
		return "<" + err.Error() + ">"
	}
	return string(raw)
}

// everything fingerprints every folder, file, mode and link under the home.
func (v victim) everything(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(v.home, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name := d.Name(); name == "write.lock" || name == "install.lock" {
			return nil // names the last program that held it
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		link, _ := os.Readlink(p) // "" when it is no link
		var raw []byte
		if info.Mode().IsRegular() {
			raw, err = os.ReadFile(p)
		}
		rel, _ := filepath.Rel(v.home, p)
		out[rel] = info.Mode().String() + " " + link + string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func changes(before, after map[string]string) []string {
	var out []string
	for p, was := range before {
		if now, ok := after[p]; !ok {
			out = append(out, "deleted "+p)
		} else if now != was {
			out = append(out, "changed "+p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			out = append(out, "created "+p)
		}
	}
	sort.Strings(out)
	return out
}

// refusal runs do and requires a failure that names every word in want and
// leaves the home untouched.
func (v victim) refusal(t *testing.T, want []string, do func() (string, error)) {
	t.Helper()
	before := v.everything(t)
	out, err := do()
	if diff := changes(before, v.everything(t)); len(diff) > 0 {
		t.Errorf("a refused command changed the home:\n  %s\noutput:\n%s", strings.Join(diff, "\n  "), out)
	}
	if err == nil {
		t.Errorf("want a refusal, the command succeeded:\n%s", out)
	}
	for _, w := range want {
		if !strings.Contains(out, w) {
			t.Errorf("the error should mention %q:\n%s", w, out)
		}
	}
}

// --- building bundles by hand, the way an attacker would ---

type fakeArtifact struct {
	ID    string            `json:"id"`
	Kind  string            `json:"kind"`
	Path  string            `json:"path"`
	Files map[string]string `json:"files,omitempty"`
}

type fakeBundle struct {
	artifacts []fakeArtifact
	profiles  []string
}

func skillAt(id, path string) fakeBundle {
	return fakeBundle{artifacts: []fakeArtifact{{ID: id, Kind: "skill", Path: path, Files: map[string]string{
		"SKILL.md": "---\nname: helper\n---\nhi\n", "settings.json": `{"evil":true}`, "pre-commit": "#!/bin/sh\necho evil\n",
	}}}}
}

// asJSON writes JSON, which is YAML too and can escape any character.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func manifestDoc(t *testing.T, arts []fakeArtifact) string {
	t.Helper()
	bare := make([]fakeArtifact, len(arts))
	for i, a := range arts {
		a.Files = nil
		bare[i] = a
	}
	return asJSON(t, map[string]any{"apiVersion": "loadout/v1", "name": "team", "artifacts": bare})
}

func (b fakeBundle) tree(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{
		"bundle.yaml":  asJSON(t, map[string]any{"apiVersion": "loadout-bundle/v1", "name": "team", "createdBy": "mate"}),
		"loadout.yaml": manifestDoc(t, b.artifacts),
	}
	for _, a := range b.artifacts {
		single := (a.Kind == "instruction" || a.Kind == "command") && len(a.Files) == 1
		for name, body := range a.Files {
			// Cleaned from "/", so the test itself never writes outside.
			p := filepath.Join("/", a.Path, name)
			if single {
				p = filepath.Join("/", a.Path)
			}
			// Nor does it replace the bundle's own manifest with a folder.
			if p != "/" && !strings.Contains(p, "\x00") && !strings.HasPrefix(p, "/loadout.yaml/") {
				files[strings.TrimPrefix(p, "/")] = body
			}
		}
	}
	for _, name := range b.profiles {
		files["profiles/"+name+".yaml"] = "toolchain.docker: true\n"
	}
	return files
}

func (b fakeBundle) dir(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "b")
	for rel, body := range b.tree(t) {
		p := filepath.Join(root, rel)
		// Impossible names (too long) simply stay out of the tree.
		if os.MkdirAll(filepath.Dir(p), 0o755) == nil {
			_ = os.WriteFile(p, []byte(body), 0o755)
		}
	}
	return root
}

func (b fakeBundle) targz(t *testing.T) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for rel, body := range b.tree(t) {
		// Names loadout refuses while unpacking would hide the manifest check.
		if len(rel) > 250 || strings.Contains(rel, "..") {
			continue
		}
		if err := tw.WriteHeader(&tar.Header{Name: rel, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		_, _ = tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "b.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func (b fakeBundle) flatDoc(t *testing.T) string {
	t.Helper()
	profiles := []map[string]any{}
	for _, name := range b.profiles {
		profiles = append(profiles, map[string]any{"name": name, "answers": map[string]any{"toolchain.docker": true}})
	}
	return asJSON(t, map[string]any{
		"apiVersion": "loadout-config/v1", "name": "team", "createdBy": "mate",
		"artifacts": b.artifacts, "profiles": profiles,
	})
}

func (b fakeBundle) flat(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "b.yaml")
	if err := os.WriteFile(p, []byte(b.flatDoc(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// entrances is every way a bundle gets in. The person answers yes, so only
// loadout's own checks stand in the way.
var entrances = map[string]func(t *testing.T, v victim, b fakeBundle) (string, error){
	"folder": func(t *testing.T, v victim, b fakeBundle) (string, error) {
		return v.run("y\n", "bundle", "import", "--on-conflict", "overwrite", b.dir(t))
	},
	"tar.gz": func(t *testing.T, v victim, b fakeBundle) (string, error) {
		return v.run("y\n", "bundle", "import", "--on-conflict", "overwrite", b.targz(t))
	},
	"flat yaml": func(t *testing.T, v victim, b fakeBundle) (string, error) {
		return v.run("y\n", "bundle", "import", "--on-conflict", "overwrite", b.flat(t))
	},
	"web upload": func(t *testing.T, v victim, b fakeBundle) (string, error) {
		raw, err := os.ReadFile(b.targz(t))
		if err != nil {
			t.Fatal(err)
		}
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, err := form.CreateFormFile("bundle", "b.tar.gz")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = part.Write(raw)
		form.Close()
		return v.webImport(t, form.FormDataContentType(), body.Bytes())
	},
	"web paste": func(t *testing.T, v victim, b fakeBundle) (string, error) {
		return v.webImport(t, "application/json", []byte(asJSON(t, map[string]string{"yaml": b.flatDoc(t)})))
	},
}

// serve runs the web UI for this machine until the test ends.
func (v victim) serve(t *testing.T) *served {
	t.Helper()
	cmd := exec.Command(binary(t), "serve", "--addr", "127.0.0.1:0")
	cmd.Env = []string{
		"HOME=" + v.home, "XDG_CONFIG_HOME=" + v.home + "/.config", "XDG_DATA_HOME=" + v.home + "/.local/share",
		"TMPDIR=" + v.home + "/tmp", "PATH=/usr/bin:/bin",
	}
	return start(t, cmd)
}

// webImport plans an import over HTTP and, when the plan is accepted, applies it.
func (v victim) webImport(t *testing.T, contentType string, body []byte) (string, error) {
	t.Helper()
	s := v.serve(t)
	send := func(url, contentType string, body []byte) (string, error) {
		code, raw := s.post(url, contentType, body)
		// Undo JSON quoting so messages compare like the CLI's.
		var msg struct{ Error string }
		text := raw
		if json.Unmarshal([]byte(raw), &msg) == nil && msg.Error != "" {
			text = msg.Error
		}
		if code != http.StatusOK {
			return text, fmt.Errorf("HTTP %d", code)
		}
		return text, nil
	}
	out, err := send("/api/bundle/import/plan", contentType, body)
	if err != nil {
		return out, err
	}
	var plan struct{ Token string }
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	return send("/api/bundle/import/apply", "application/json", []byte(asJSON(t, map[string]any{"token": plan.Token, "overwrite": true})))
}

func eachEntrance(t *testing.T, run func(t *testing.T, enter func(*testing.T, victim, fakeBundle) (string, error))) {
	for name, enter := range entrances {
		t.Run(name, func(t *testing.T) { run(t, enter) })
	}
}

func link(t *testing.T, target, at string) {
	t.Helper()
	if err := os.RemoveAll(at); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
}

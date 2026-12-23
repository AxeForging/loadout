//go:build integration

package integration

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// planUpload sends a bundle file to the import review.
func (s *served) planUpload(name string, content []byte) (int, string) {
	s.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("bundle", name)
	if err != nil {
		s.t.Fatal(err)
	}
	_, _ = fw.Write(content)
	_ = mw.Close()
	return s.post("/api/bundle/import/plan", mw.FormDataContentType(), body.Bytes())
}

func filesIn(t *testing.T, dir string) []string {
	t.Helper()
	found, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func exportBundles(t *testing.T) (archive, flat []byte) {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "shared")
	tgz, yml := filepath.Join(e.home, "b.tar.gz"), filepath.Join(e.home, "b.yaml")
	e.mustRun("bundle", "export", "--archive", "--out", tgz)
	e.mustRun("bundle", "export", "--flat", "--out", yml)
	return []byte(mustRead(t, tgz)), []byte(mustRead(t, yml))
}

func TestServe_ImportsLeaveNoTempFiles(t *testing.T) {
	archive, flat := exportBundles(t)
	for name, sig := range map[string]os.Signal{"interrupt": os.Interrupt, "terminate": syscall.SIGTERM} {
		t.Run(name, func(t *testing.T) {
			s := serve(t)
			s.signal = sig
			tmp := filepath.Join(s.env.home, "tmp")
			code, body := s.planUpload("b.yaml", flat)
			if code != 200 {
				t.Fatalf("plan = %d %s", code, body)
			}
			var plan struct{ Token string }
			if err := json.Unmarshal([]byte(body), &plan); err != nil {
				t.Fatal(err)
			}
			code, body, _ = s.send("POST", "/api/bundle/import/apply", `{"token":"`+plan.Token+`"}`, map[string]string{"Content-Type": "application/json"})
			if code != 200 {
				t.Fatalf("apply = %d %s", code, body)
			}
			s.planUpload("b.tar.gz", []byte("nonsense"))
			if left := filesIn(t, tmp); len(left) != 0 {
				t.Errorf("left after an applied and a refused import: %v", left)
			}
			// Two reviews nobody finishes.
			s.planUpload("b.tar.gz", archive)
			s.planUpload("b.yaml", flat)
			if len(filesIn(t, tmp)) == 0 {
				t.Fatal("an open review should have its files; this test would prove nothing")
			}
			s.stop()
			if left := filesIn(t, tmp); len(left) != 0 {
				t.Errorf("left after the server ended: %v", left)
			}
		})
	}
}

func TestBundleImport_EndedWhileAskingLeavesNoTempFiles(t *testing.T) {
	archive, _ := exportBundles(t)
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		e := newEnv(t)
		e.mustRun("init")
		tmp := e.mkdir("tmp")
		t.Setenv("TMPDIR", tmp)
		file := filepath.Join(e.home, "b.tar.gz")
		mustWrite(t, file, string(archive))
		before := mustRead(t, e.store("loadout.yaml"))
		out, err := e.signalAt(sig, "bundle", "import", file)
		if err == nil {
			t.Errorf("%v: ended as if all went well:\n%s", sig, out)
		}
		if left := filesIn(t, tmp); len(left) != 0 {
			t.Errorf("%v: left %v\n%s", sig, left, out)
		}
		if mustRead(t, e.store("loadout.yaml")) != before {
			t.Errorf("%v: the store changed", sig)
		}
	}
}

func TestBundleImport_FileThatIsNoBundleSaysSo(t *testing.T) {
	archive, _ := exportBundles(t)
	e := newEnv(t)
	e.mustRun("init")
	for name, c := range map[string]struct {
		file, content string
		want          []string
	}{
		"web page":       {"b.loadout.tar.gz", "<html><body>Not found</body></html>", []string{"not a gzip archive", "download"}},
		"zip":            {"b.tar.gz", "PK\x03\x04rest", []string{"not a gzip archive"}},
		"tgz, capitals":  {"b.TGZ", "nope", []string{"not a gzip archive"}},
		"empty":          {"b.tar.gz", "", []string{"empty"}},
		"truncated":      {"b.tar.gz", string(archive[:len(archive)/2]), []string{"damaged"}},
		"only the magic": {"b.tar.gz", "\x1f\x8b", []string{"damaged"}},
	} {
		t.Run(name, func(t *testing.T) {
			file := filepath.Join(e.home, c.file)
			mustWrite(t, file, c.content)
			out, err := e.run("", "bundle", "import", "--yes", file)
			if err == nil {
				t.Fatal("want an error")
			}
			wantContains(t, out, append(c.want, "bundle not imported")...)
			if strings.Contains(strings.ToLower(out), "yaml") {
				t.Errorf("a broken archive must not be explained as YAML:\n%s", out)
			}
		})
	}
	code, body := serve(t).planUpload("b.loadout.tar.gz", []byte("<html>"))
	if code != 400 || !strings.Contains(body, "not a gzip archive") {
		t.Errorf("web upload = %d %s", code, body)
	}
}

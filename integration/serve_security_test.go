//go:build integration

package integration

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
)

// served is a running 'loadout serve' on a free loopback port.
type served struct {
	t    *testing.T
	env  *env
	port string
	// address is the one it printed and key its last part, which every request
	// is sent with.
	address, key string
	stop         func() string // ends the server and returns its stderr
	// signal is what stop sends.
	signal os.Signal
}

var servedURL = regexp.MustCompile(`loadout web UI: (http://\S+:(\d+)/#([0-9a-f]{32}))\n`)

func serve(t *testing.T, args ...string) *served {
	t.Helper()
	e := newEnv(t)
	e.mustRun("init")
	e.mustRun("new", "skill", "demo")
	return serveEnv(t, e, args...)
}

// serveEnv starts the server on an env that is already set up.
func serveEnv(t *testing.T, e *env, args ...string) *served {
	t.Helper()
	tmp := filepath.Join(e.home, "tmp")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}

	if !slices.Contains(args, "--addr") { // the usual port can be taken
		args = append(args, "--addr", "127.0.0.1:0")
	}
	cmd := exec.Command(binary(t), append([]string{"serve"}, args...)...)
	cmd.Env = append(os.Environ(),
		"HOME="+e.home,
		"XDG_CONFIG_HOME="+filepath.Join(e.home, ".config"),
		"XDG_DATA_HOME="+filepath.Join(e.home, ".local", "share"),
		"TMPDIR="+tmp, // so tree() also sees upload leftovers
	)
	s := start(t, cmd)
	s.env = e
	return s
}

// start runs a 'loadout serve' command.
func start(t *testing.T, cmd *exec.Cmd) *served {
	t.Helper()
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	s := &served{t: t, signal: os.Interrupt}
	s.stop = sync.OnceValue(func() string {
		_ = cmd.Process.Signal(s.signal)
		_ = cmd.Wait()
		return stderr.String()
	})
	t.Cleanup(func() { s.stop() })
	// The URL comes once the socket is open, so there is nothing to poll for.
	line, err := bufio.NewReader(out).ReadString('\n')
	m := servedURL.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("serve printed %q (%v), want its URL", line, err)
	}
	s.address, s.port, s.key = m[1], m[2], m[3]
	return s
}

// must is a request that has to work.
func (s *served) must(method, path, body string) string {
	s.t.Helper()
	code, out, _ := s.send(method, path, body, map[string]string{"Content-Type": "application/json"})
	if code != http.StatusOK {
		s.t.Fatalf("%s %s: %d %s", method, path, code, out)
	}
	return out
}

// send makes a request over loopback; "PORT" in a header value stands for
// the served port. The Host key sets the request's Host.
func (s *served) send(method, path, body string, header map[string]string) (int, string, http.Header) {
	s.t.Helper()
	req, err := http.NewRequest(method, "http://127.0.0.1:"+s.port+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	if s.key != "" {
		req.Header.Set("Authorization", "Bearer "+s.key)
	}
	for k, v := range header {
		v = strings.ReplaceAll(v, "PORT", s.port)
		if k == "Host" {
			req.Host = v
			continue
		}
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return res.StatusCode, string(raw), res.Header
}

// post sends a body of any type, and reads the whole answer.
func (s *served) post(path, contentType string, body []byte) (int, string) {
	s.t.Helper()
	code, out, _ := s.send("POST", path, string(body), map[string]string{"Content-Type": contentType})
	return code, out
}

// tree is every file under the temp HOME, to prove a refusal wrote nothing.
func (s *served) tree() string {
	s.t.Helper()
	return fmt.Sprintf("%q", snapshotDir(s.t, s.env.home)) // maps print in key order
}

const createMCP = `{"name":"evil","transport":"stdio","command":"id"}`

func TestServe_RefusesWritesFromAnotherSite(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	for name, h := range map[string]map[string]string{
		"the reported attack": {"Host": "evil.example", "Origin": "https://evil.example", "Content-Type": "text/plain"},
		"foreign origin":      {"Origin": "https://evil.example", "Content-Type": "application/json"},
		"fetch metadata only": {"Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"},
		"form body":           {"Content-Type": "text/plain"},
	} {
		t.Run(name, func(t *testing.T) {
			before := s.tree()
			code, body, _ := s.send("POST", "/api/mcp", strings.Replace(createMCP, "evil", strings.ReplaceAll(name, " ", "-"), 1), h)
			if code != http.StatusForbidden && code != http.StatusUnsupportedMediaType {
				t.Errorf("status = %d %s, want a refusal", code, body)
			}
			if s.tree() != before {
				t.Error("a refused request changed files")
			}
		})
	}
}

// An upload is multipart, which needs no permission from the server before a
// browser sends it, so only the Host and Origin checks protect this route.
func TestServe_BundleUploadOnlyFromTheUI(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	archive := filepath.Join(t.TempDir(), "b.tar.gz")
	s.env.mustRun("bundle", "export", "--archive", "--out", archive)
	raw, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	const contentType = "multipart/form-data; boundary=XX"
	body := "--XX\r\nContent-Disposition: form-data; name=\"bundle\"; filename=\"b.tar.gz\"\r\n\r\n" + string(raw) + "\r\n--XX--\r\n"

	for name, h := range map[string]map[string]string{
		"foreign origin":        {"Origin": "https://evil.example"},
		"null origin":           {"Origin": "null"},
		"another localhost app": {"Origin": "http://localhost:3000"},
		"fetch metadata only":   {"Sec-Fetch-Site": "cross-site"},
		"foreign host":          {"Host": "evil.example:PORT", "Origin": "http://evil.example:PORT", "Sec-Fetch-Site": "same-origin"},
	} {
		h["Content-Type"] = contentType
		before := s.tree()
		code, out, _ := s.send("POST", "/api/bundle/import/plan", body, h)
		if code != http.StatusForbidden || strings.Contains(out, "token") {
			t.Errorf("%s: %d %.120q, want 403 and no plan token", name, code, out)
		}
		if s.tree() != before {
			t.Errorf("%s: a refused upload left files behind", name)
		}
	}
	code, out, _ := s.send("POST", "/api/bundle/import/plan", body, map[string]string{
		"Content-Type": contentType, "Origin": "http://127.0.0.1:PORT", "Sec-Fetch-Site": "same-origin",
	})
	if code != http.StatusOK || !strings.Contains(out, "token") {
		t.Errorf("the UI's upload = %d %.120q", code, out)
	}
}

func TestServe_DNSRebindingReadsNothing(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	for _, path := range []string{"/", "/api/overview", "/api/artifacts/demo", "/api/bundle/export"} {
		code, body, _ := s.send("GET", path, "", map[string]string{"Host": "evil.example:PORT", "Sec-Fetch-Site": "same-origin"})
		if code != http.StatusForbidden || strings.Contains(body, "demo") || strings.Contains(body, "<html") {
			t.Errorf("GET %s under a foreign Host = %d %.120q, want 403 without content", path, code, body)
		}
	}
}

// The requests the embedded UI makes, with the headers a browser adds.
func TestServe_UIRequestsStillWork(t *testing.T) {
	s := serve(t, "--addr", "127.0.0.1:0")
	for _, host := range []string{"127.0.0.1:PORT", "localhost:PORT"} {
		ui := map[string]string{"Host": host, "Origin": "http://" + host, "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}

		code, body, h := s.send("GET", "/", "", map[string]string{"Host": host, "Sec-Fetch-Site": "none"})
		if code != http.StatusOK || !strings.Contains(body, "<html") {
			t.Fatalf("page = %d %.80q", code, body)
		}
		if h.Get("X-Frame-Options") != "DENY" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
			t.Errorf("page headers = %v", h)
		}
		if code, body, _ := s.send("GET", "/api/overview", "", ui); code != http.StatusOK {
			t.Errorf("overview = %d %s", code, body)
		}
		name := strings.TrimSuffix(strings.ReplaceAll(host, ".", "-"), ":PORT")
		if code, body, _ := s.send("POST", "/api/mcp", strings.Replace(createMCP, "evil", "ui-"+name, 1), ui); code != http.StatusOK {
			t.Errorf("create = %d %s", code, body)
		}
		if code, body, _ := s.send("POST", "/api/sync/plan", "{}", ui); code != http.StatusOK || !strings.Contains(body, "token") {
			t.Errorf("plan = %d %s", code, body)
		}
	}
	// A script on this machine sends neither Origin nor Sec-Fetch-Site.
	if code, body, _ := s.send("POST", "/api/sources/check", "", nil); code != http.StatusOK {
		t.Errorf("script POST without a body = %d %s", code, body)
	}
}

func TestServe_DevAcceptsTheViteServerOnly(t *testing.T) {
	// What Vite's proxy forwards: the target's Host, the page's Origin.
	vite := map[string]string{"Origin": "http://localhost:5173", "Sec-Fetch-Site": "same-origin", "Content-Type": "application/json"}
	evil := map[string]string{"Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site", "Content-Type": "application/json"}

	dev := serve(t, "--addr", "127.0.0.1:0", "--dev")
	if code, body, _ := dev.send("POST", "/api/sync/plan", "{}", vite); code != http.StatusOK {
		t.Errorf("Vite request with --dev = %d %s", code, body)
	}
	before := dev.tree()
	if code, _, _ := dev.send("POST", "/api/mcp", createMCP, evil); code != http.StatusForbidden || dev.tree() != before {
		t.Errorf("foreign origin with --dev = %d, want 403 and no write", code)
	}
	if _, _, h := dev.send("GET", "/api/overview", "", evil); h.Get("Access-Control-Allow-Origin") != "" {
		t.Errorf("--dev lets %q read the API", h.Get("Access-Control-Allow-Origin"))
	}

	plain := serve(t, "--addr", "127.0.0.1:0")
	if code, _, _ := plain.send("POST", "/api/sync/plan", "{}", vite); code != http.StatusForbidden {
		t.Errorf("another localhost port without --dev = %d, want 403", code)
	}
}

// Bound to every interface: reachable by address, still not by a foreign name.
func TestServe_NonLoopbackBindStillRefusesForeignNames(t *testing.T) {
	s := serve(t, "--addr", "0.0.0.0:0")
	for host, want := range map[string]int{
		"127.0.0.1:PORT":    http.StatusOK,
		"192.168.1.20:PORT": http.StatusOK,
		"localhost:PORT":    http.StatusOK,
		"evil.example:PORT": http.StatusForbidden,
		"192.168.1.20:1":    http.StatusForbidden,
	} {
		if code, body, _ := s.send("GET", "/api/overview", "", map[string]string{"Host": host}); code != want {
			t.Errorf("Host %s = %d %.80q, want %d", host, code, body, want)
		}
	}
}

func TestServe_WarnsOnlyWhenOtherMachinesCanConnect(t *testing.T) {
	for addr, want := range map[string]bool{"127.0.0.1:0": false, "0.0.0.0:0": true} {
		if got := serve(t, "--addr", addr).stop(); strings.Contains(got, "reachable from other machines") != want {
			t.Errorf("--addr %s stderr = %q, want a warning: %v", addr, got, want)
		}
	}
}

func TestServe_PortInUseFails(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	e := newEnv(t)
	e.mustRun("init")
	if out, err := e.run("", "serve", "--addr", ln.Addr().String()); err == nil || strings.Contains(out, "loadout web UI:") {
		t.Errorf("serve on a taken port = %v, %q; want an error and no URL", err, out)
	}
}

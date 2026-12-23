package web

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/AxeForging/loadout/internal/bundle"
)

const mcpBody = `{"name":"written","transport":"stdio","command":"id"}`

// guarded is a server plus a view of everything it could write.
type guarded struct {
	t   *testing.T
	srv *Server
	h   http.Handler
}

func newGuarded(t *testing.T) *guarded {
	t.Helper()
	srv, _ := newTestServer(t)
	// Uploads and exports use temp files: keep them where tree() looks.
	tmp := filepath.Join(filepath.Dir(srv.opts.Engine.Store.Root), "tmp")
	if err := os.Mkdir(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", tmp)
	return &guarded{t: t, srv: srv, h: srv.signedIn()}
}

func (g *guarded) tree() string {
	g.t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(filepath.Dir(g.srv.opts.Engine.Store.Root), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		raw, err := os.ReadFile(path)
		b.WriteString(path + "\x00" + string(raw) + "\x00")
		return err
	})
	if err != nil {
		g.t.Fatal(err)
	}
	return b.String()
}

// refused sends req and fails unless it gets want, a JSON error, no store
// content and no change on disk.
func (g *guarded) refused(req *http.Request, want int) {
	g.t.Helper()
	before := g.tree()
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != want {
		g.t.Errorf("%s %s = %d %.120q, want %d", req.Method, req.URL.Path, rec.Code, body, want)
	}
	if req.Method != "HEAD" && !strings.HasPrefix(body, `{"error":"`) || strings.Contains(body, "demo") || strings.Contains(body, "<html") {
		g.t.Errorf("%s %s: refusal body = %.120q, want only an error", req.Method, req.URL.Path, body)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		g.t.Errorf("%s %s: refusal lacks the security headers", req.Method, req.URL.Path)
	}
	if g.tree() != before {
		g.t.Errorf("%s %s: a refused request changed files", req.Method, req.URL.Path)
	}
}

func (g *guarded) accepted(req *http.Request) {
	g.t.Helper()
	rec := httptest.NewRecorder()
	g.h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		g.t.Errorf("%s %s = %d %.120q, want 200", req.Method, req.URL.Path, rec.Code, rec.Body)
	}
}

func TestGuard_HostMustBeTheServedAddress(t *testing.T) {
	for _, host := range []string{
		"evil.example", "evil.example:4600",
		"localhost.evil.example:4600", "127.0.0.1.evil.example:4600",
		"evil-localhost:4600", "evil.127.0.0.1:4600",
		"localhost:4600.evil.example", "127.0.0.1:46001", "127.0.0.1:460",
		"127.0.0.1:80", "localhost:4601", "127.0.0.1", "localhost", "localhost:",
		"localhost.:4600", "127.0.0.1.:4600",
		"[::1]:4600", "127.0.0.2:4600", "192.168.1.20:4600", "0.0.0.0:4600", "2130706433:4600",
		"localhost:4600@evil.example", "user@localhost:4600", "user@127.0.0.1:4600",
		"", " localhost:4600", "localhost:4600,evil.example",
	} {
		t.Run("refuses "+host, func(t *testing.T) {
			g := newGuarded(t)
			read := uiRequest("GET", "/api/overview", nil)
			read.Host = host
			g.refused(read, http.StatusForbidden)
			write := uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))
			write.Host = host
			write.Header.Set("Origin", "http://"+host) // what a rebound page sends
			write.Header.Set("Sec-Fetch-Site", "same-origin")
			g.refused(write, http.StatusForbidden)
		})
	}
	for _, host := range []string{"127.0.0.1:4600", "localhost:4600", "LocalHost:4600"} {
		t.Run("accepts "+host, func(t *testing.T) {
			g := newGuarded(t)
			read := uiRequest("GET", "/api/overview", nil)
			read.Host = host
			g.accepted(read)
			write := uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))
			write.Host = host
			write.Header.Set("Origin", "http://"+strings.ToLower(host))
			g.accepted(write)
		})
	}
}

func TestGuard_HostFollowsTheBoundAddress(t *testing.T) {
	for _, tc := range []struct {
		configured, bound string
		accept, refuse    []string
	}{
		{
			"[::1]:4600", "[::1]:4600",
			[]string{"[::1]:4600", "localhost:4600"},
			[]string{"::1:4600", "[::1]", "[::1]:4601", "127.0.0.1:4600", "[::2]:4600"},
		},
		{
			"127.0.0.1:80", "127.0.0.1:80",
			[]string{"127.0.0.1", "localhost", "127.0.0.1:80"},
			[]string{"evil.example", "127.0.0.1:4600", "127.0.0.1:8080", ""},
		},
		{"[::1]:80", "[::1]:80", []string{"[::1]", "[::1]:80", "localhost"}, []string{"::1", "[::2]"}},
		{
			"192.168.1.20:4600", "192.168.1.20:4600",
			[]string{"192.168.1.20:4600"},
			[]string{"localhost:4600", "127.0.0.1:4600", "192.168.1.21:4600", "evil.example:4600"},
		},
		{
			"nas.lan:4600", "192.168.1.20:4600",
			[]string{"nas.lan:4600", "NAS.lan:4600", "192.168.1.20:4600"},
			[]string{"evil.nas.lan:4600", "nas.lan.evil.example:4600", "nas.lan"},
		},
		{
			":4600", "[::]:4600",
			[]string{"localhost:4600", "192.168.1.20:4600", "[fd00::1]:4600"},
			[]string{"evil.example:4600", "192.168.1.20.evil.example:4600", "192.168.1.20:4601", "192.168.1.20", ":4600", ""},
		},
		{
			"0.0.0.0:80", "0.0.0.0:80",
			[]string{"192.168.1.20", "192.168.1.20:80", "localhost"},
			[]string{"evil.example", "192.168.1.20:4600", ""},
		},
	} {
		g := newGuard(tc.configured, tc.bound, false)
		for _, host := range tc.accept {
			if !g.hostAllowed(host) {
				t.Errorf("--addr %s refuses Host %q", tc.configured, host)
			}
		}
		for _, host := range tc.refuse {
			if g.hostAllowed(host) {
				t.Errorf("--addr %s accepts Host %q", tc.configured, host)
			}
		}
	}
}

// h is a header list: the same name can come twice.
type h [][2]string

func (hs h) on(req *http.Request) *http.Request {
	for _, kv := range hs {
		req.Header.Add(kv[0], kv[1])
	}
	return req
}

func TestGuard_WritesMustComeFromTheUI(t *testing.T) {
	for name, hs := range map[string]h{
		"foreign origin":                   {{"Origin", "https://evil.example"}},
		"foreign origin, same port":        {{"Origin", "http://evil.example:4600"}},
		"origin that starts like ours":     {{"Origin", "http://127.0.0.1:4600.evil.example"}},
		"origin that ends like ours":       {{"Origin", "http://evil.example/127.0.0.1:4600"}},
		"another localhost port":           {{"Origin", "http://localhost:3000"}},
		"same address, another port":       {{"Origin", "http://127.0.0.1:3000"}},
		"same address, no port":            {{"Origin", "http://127.0.0.1"}},
		"other name for this server":       {{"Origin", "http://localhost:4600"}},
		"https against http":               {{"Origin", "https://127.0.0.1:4600"}},
		"null origin":                      {{"Origin", "null"}},
		"empty origin":                     {{"Origin", ""}},
		"userinfo origin":                  {{"Origin", "http://127.0.0.1:4600@evil.example"}},
		"second origin foreign":            {{"Origin", "http://127.0.0.1:4600"}, {"Origin", "https://evil.example"}},
		"cross-site without origin":        {{"Sec-Fetch-Site", "cross-site"}},
		"same-site without origin":         {{"Sec-Fetch-Site", "same-site"}},
		"unknown site value":               {{"Sec-Fetch-Site", "x"}},
		"cross-site with our origin":       {{"Sec-Fetch-Site", "cross-site"}, {"Origin", "http://127.0.0.1:4600"}},
		"same-origin with foreign origin":  {{"Sec-Fetch-Site", "same-origin"}, {"Origin", "https://evil.example"}},
		"same-origin with the Vite origin": {{"Sec-Fetch-Site", "same-origin"}, {"Origin", "http://localhost:5173"}},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			g := newGuarded(t)
			g.refused(hs.on(uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))), http.StatusForbidden)
			g.refused(hs.on(uiRequest("DELETE", "/api/profiles/demo", nil)), http.StatusForbidden)
		})
	}
	for name, hs := range map[string]h{
		"a current browser":              {{"Origin", "http://127.0.0.1:4600"}, {"Sec-Fetch-Site", "same-origin"}},
		"a browser without fetch data":   {{"Origin", "http://127.0.0.1:4600"}},
		"a script":                       {},
		"a request typed in the browser": {{"Sec-Fetch-Site", "none"}},
	} {
		t.Run("accepts "+name, func(t *testing.T) {
			newGuarded(t).accepted(hs.on(uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))))
		})
	}
	t.Run("following a link to the page still works", func(t *testing.T) {
		newGuarded(t).accepted(h{{"Sec-Fetch-Site", "cross-site"}}.on(uiRequest("GET", "/", nil)))
	})
}

func TestGuard_DevTrustsLoopbackPagesOnly(t *testing.T) {
	srv, _ := newTestServer(t)
	srv.opts.Dev = true
	g := &guarded{t: t, srv: srv, h: srv.signedIn()}
	for _, origin := range []string{
		"https://evil.example", "null", "", "http://localhost.evil.example:5173", "http://evil-localhost:5173",
		"http://localhost:5173@evil.example", "http://user@localhost:5173", "https://localhost:5173",
		"http://localhost:5173/", "http://192.168.1.20:5173",
	} {
		req := h{{"Origin", origin}, {"Sec-Fetch-Site", "cross-site"}}.on(uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody)))
		g.refused(req, http.StatusForbidden)

		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, h{{"Origin", origin}}.on(uiRequest("GET", "/api/overview", nil)))
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("origin %q may read the API: %q", origin, got)
		}
	}
	for i, origin := range []string{"http://localhost:5173", "http://127.0.0.1:5174", "http://[::1]:5173"} {
		body := strings.Replace(mcpBody, "written", "written-"+string(rune('a'+i)), 1)
		req := h{{"Origin", origin}, {"Sec-Fetch-Site", "same-site"}}.on(uiRequest("POST", "/api/mcp", strings.NewReader(body)))
		rec := httptest.NewRecorder()
		g.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Header().Get("Access-Control-Allow-Origin") != origin {
			t.Errorf("dev origin %s = %d, allowed %q", origin, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
		rec = httptest.NewRecorder()
		g.h.ServeHTTP(rec, h{{"Origin", origin}}.on(uiRequest("OPTIONS", "/api/profiles/x", nil)))
		if rec.Code != http.StatusNoContent || !strings.Contains(rec.Header().Get("Access-Control-Allow-Methods"), "DELETE") || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
			t.Errorf("dev preflight from %s = %d %v", origin, rec.Code, rec.Header())
		}
	}
	foreign := h{{"Origin", "http://localhost:5173"}}.on(uiRequest("GET", "/api/overview", nil))
	foreign.Host = "evil.example:4600"
	g.refused(foreign, http.StatusForbidden)
}

func TestGuard_BodyMustBeJSON(t *testing.T) {
	for _, ct := range []string{
		"", "text/plain", "text/plain; application/json", "application/x-www-form-urlencoded",
		"multipart/form-data; boundary=x", "application/json-evil", "text/json", "application", ";",
	} {
		g := newGuarded(t)
		req := uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))
		req.Header.Del("Content-Type")
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		g.refused(req, http.StatusUnsupportedMediaType)

		req = req.Clone(req.Context())
		req.Body, req.ContentLength = io.NopCloser(strings.NewReader(mcpBody)), -1 // chunked
		g.refused(req, http.StatusUnsupportedMediaType)
	}
	for _, ct := range []string{"application/json", "application/json; charset=utf-8", "Application/JSON"} {
		req := uiRequest("POST", "/api/mcp", strings.NewReader(mcpBody))
		req.Header.Set("Content-Type", ct)
		newGuarded(t).accepted(req)
	}
}

func TestGuard_BodySizeIsLimited(t *testing.T) {
	// Valid JSON whose size is exactly n, so only the limit can refuse it.
	sized := func(n int) []byte {
		body := []byte(mcpBody)
		return append(body[:len(body)-1], append(bytes.Repeat([]byte(" "), n-len(body)), '}')...)
	}
	for name, length := range map[string]int64{"declared": 0, "chunked": -1} {
		t.Run(name, func(t *testing.T) {
			for _, path := range []string{"/api/mcp", "/api/sync/plan", "/api/sync/apply"} {
				req := uiRequest("POST", path, bytes.NewReader(sized(maxJSONBody+1)))
				if length < 0 {
					req.ContentLength = -1
				}
				newGuarded(t).refused(req, http.StatusRequestEntityTooLarge)
			}
			newGuarded(t).accepted(uiRequest("POST", "/api/mcp", bytes.NewReader(sized(maxJSONBody))))
		})
	}
	// A pasted bundle may be larger than other bodies, up to the upload limit.
	paste := func(n int) *http.Request {
		return uiRequest("POST", bundleImportPath, bytes.NewReader(sized(n)))
	}
	newGuarded(t).refused(paste(maxBundleUploadSize+1), http.StatusRequestEntityTooLarge)
	newGuarded(t).refused(paste(maxJSONBody+1), http.StatusBadRequest) // reaches the handler: no yaml field
}

type form struct {
	contentType string
	body        []byte
}

// foreignForms are working bodies: the upload is a bundle that would import.
func foreignForms(t *testing.T) []form {
	t.Helper()
	upload, contentType := bundleUpload(t)
	return []form{
		{contentType, upload},
		{"application/x-www-form-urlencoded", []byte("name=written&transport=stdio&command=id")},
		{"text/plain", []byte(mcpBody)},
	}
}

func bundleUpload(t *testing.T) ([]byte, string) {
	t.Helper()
	from, _ := newTestServer(t)
	tmp, err := bundle.ExportArchiveTemp(from.opts.Engine.Store, "test")
	if err != nil {
		t.Fatal(err)
	}
	defer tmp.Cleanup()
	raw, err := os.ReadFile(tmp.Path)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormFile("bundle", "b.loadout.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(raw)
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), mw.FormDataContentType()
}

func TestGuard_BundleUploadWorksFromTheUI(t *testing.T) {
	body, contentType := bundleUpload(t)
	req := uiRequest("POST", bundleImportPath, bytes.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	newGuarded(t).accepted(h{{"Origin", "http://127.0.0.1:4600"}, {"Sec-Fetch-Site", "same-origin"}}.on(req))
}

func TestGuard_CoversEveryRoute(t *testing.T) {
	g := newGuarded(t)
	if len(g.srv.mux.patterns) < 30 {
		t.Fatalf("only %d routes recorded: %v", len(g.srv.mux.patterns), g.srv.mux.patterns)
	}
	for _, pattern := range append(g.srv.mux.patterns, "/api/added/later") {
		methods := []string{"GET", "HEAD", "OPTIONS", "POST", "PUT", "PATCH", "DELETE", "ODD"}
		path := pattern
		if method, rest, ok := strings.Cut(pattern, " "); ok {
			methods, path = []string{method}, rest
		}
		path = strings.NewReplacer("{id}", "demo", "{name}", "demo").Replace(path)
		for _, method := range methods {
			t.Run(method+" "+path, func(t *testing.T) {
				g := newGuarded(t)
				with := func(k, v string) *http.Request {
					req := uiRequest(method, path, strings.NewReader("{}"))
					if k == "Host" {
						req.Host = v
					} else {
						req.Header.Set(k, v)
					}
					return req
				}
				g.refused(with("Host", "evil.example:4600"), http.StatusForbidden)
				if method != "GET" && method != "HEAD" && method != "OPTIONS" {
					g.refused(with("Origin", "https://evil.example"), http.StatusForbidden)
					g.refused(with("Origin", "null"), http.StatusForbidden)
					g.refused(with("Sec-Fetch-Site", "cross-site"), http.StatusForbidden)
					// The bodies a page can send to another site unasked.
					for _, form := range foreignForms(t) {
						for _, from := range []h{
							{{"Origin", "https://evil.example"}, {"Sec-Fetch-Site", "cross-site"}},
							{{"Origin", "https://evil.example"}},
							{{"Origin", "null"}},
							{{"Origin", "http://localhost:3000"}, {"Sec-Fetch-Site", "same-site"}},
							{{"Sec-Fetch-Site", "cross-site"}},
						} {
							req := uiRequest(method, path, bytes.NewReader(form.body))
							req.Header.Set("Content-Type", form.contentType)
							g.refused(from.on(req), http.StatusForbidden)
						}
					}
				}
				g.refused(with("Content-Type", "text/plain"), http.StatusUnsupportedMediaType)

				rec := httptest.NewRecorder()
				g.h.ServeHTTP(rec, with("Origin", "http://127.0.0.1:4600"))
				switch rec.Code {
				case http.StatusForbidden, http.StatusUnsupportedMediaType, http.StatusRequestEntityTooLarge:
					t.Errorf("the UI's own request is refused: %d %s", rec.Code, rec.Body)
				}
				if rec.Header().Get("Content-Security-Policy") != contentSecurityPolicy {
					t.Error("no Content-Security-Policy")
				}
				if got := rec.Header().Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
					t.Errorf("Cross-Origin-Resource-Policy = %q, want same-origin", got)
				}
			})
		}
	}
}

// The test above sees the routes of s.mux. This one keeps every route there:
// a handler registered on another mux would be outside the guard unseen.
func TestGuard_RoutesAreOnlyRegisteredOnTheGuardedMux(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if ok && fn.Recv != nil && (fn.Name.Name == "Handle" || fn.Name.Name == "HandleFunc" || fn.Name.Name == "api") {
				continue // routeMux itself, and api, whose calls are counted
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if ok && sel.Sel.Name == "api" {
					found++
				}
				if !ok || sel.Sel.Name != "Handle" && sel.Sel.Name != "HandleFunc" {
					return true
				}
				found++
				recv, ok := sel.X.(*ast.SelectorExpr)
				if !ok || recv.Sel.Name != "mux" {
					t.Errorf("%s: route registered outside s.mux", fset.Position(call.Pos()))
				}
				return true
			})
		}
	}
	srv, _ := newTestServer(t)
	if found != len(srv.mux.patterns) {
		t.Errorf("%d registrations in the source, %d recorded routes", found, len(srv.mux.patterns))
	}
}

func TestURL_IsOneABrowserCanOpen(t *testing.T) {
	for addr, want := range map[string]struct {
		url   string
		local bool
	}{
		"127.0.0.1:4600":    {"http://127.0.0.1:4600", true},
		"[::1]:4600":        {"http://[::1]:4600", true},
		"0.0.0.0:4600":      {"http://localhost:4600", false},
		"[::]:4600":         {"http://localhost:4600", false},
		"192.168.1.20:4600": {"http://192.168.1.20:4600", false},
	} {
		a, err := net.ResolveTCPAddr("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		url, local := URL(a)
		if url != want.url || local != want.local {
			t.Errorf("URL(%s) = %q, %v; want %q, %v", addr, url, local, want.url, want.local)
		}
		if g := newGuard(addr, addr, false); !g.hostAllowed(strings.TrimPrefix(url, "http://")) {
			t.Errorf("the printed URL %s is refused by the guard", url)
		}
	}
}

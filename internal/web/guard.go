package web

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
)

// maxJSONBody caps every request body except a bundle upload.
const maxJSONBody = 4 << 20

const bundleImportPath = "/api/bundle/import/plan"

// contentSecurityPolicy lets the embedded UI load only itself. Inline styles
// (index.html, React style props) and data: fonts (inlined by Vite) are what
// the build really uses; scripts are never inline.
const contentSecurityPolicy = "default-src 'self'; style-src 'self' 'unsafe-inline'; font-src 'self' data:; " +
	"img-src 'self' data:; object-src 'none'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'"

// routeMux remembers its patterns, so a test can prove the guard covers
// every route.
type routeMux struct {
	*http.ServeMux
	patterns []string
}

func (m *routeMux) HandleFunc(pattern string, h http.HandlerFunc) { m.Handle(pattern, h) }

func (m *routeMux) Handle(pattern string, h http.Handler) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.Handle(pattern, h)
}

// guard decides, before routing, whether a request comes from loadout's own
// UI (or a local script) and not from another web page: any site the
// user visits could otherwise try to write to the store (cross-site requests)
// or read it (DNS rebinding: a foreign name that resolves to this machine).
// It comes before the login, so a leaked key is no use to such a page.
type guard struct {
	hosts map[string]bool // exact Host values served
	// anyIPPort is set when bound to every interface: the server's addresses
	// aren't known up front, so any literal IP with this port is accepted.
	// Rebinding needs a name, so a literal IP can't be used for it.
	anyIPPort string
	dev       bool
}

// newGuard derives the accepted Host values from the address the user
// configured and the one the server is bound to.
func newGuard(configured, bound string, dev bool) *guard {
	g := &guard{hosts: map[string]bool{}, dev: dev}
	boundHost, port, _ := net.SplitHostPort(bound)
	add := func(host string) {
		g.hosts[strings.ToLower(net.JoinHostPort(host, port))] = true
		if port == "80" { // browsers leave the default port out
			g.hosts[strings.TrimSuffix(strings.ToLower(net.JoinHostPort(host, port)), ":80")] = true
		}
	}
	// A name the user typed in --addr is one they want to be reached by.
	if name, _, err := net.SplitHostPort(configured); err == nil && name != "" {
		add(name)
	}
	ip, err := netip.ParseAddr(boundHost)
	switch {
	case err != nil:
	case ip.IsUnspecified():
		g.anyIPPort = port
		add("localhost")
	default:
		add(ip.WithZone("").String())
		if ip.IsLoopback() {
			add("localhost")
		}
	}
	return g
}

func (g *guard) hostAllowed(host string) bool {
	if g.hosts[strings.ToLower(host)] {
		return true
	}
	if g.anyIPPort == "" {
		return false
	}
	if ap, err := netip.ParseAddrPort(host); err == nil {
		return fmt.Sprint(ap.Port()) == g.anyIPPort
	}
	_, err := netip.ParseAddr(strings.Trim(host, "[]"))
	return err == nil && g.anyIPPort == "80"
}

// sameSite reports whether a request comes from this server's own page.
// Browsers always send Origin on a cross-site write; a request with neither
// header comes from a program, which could forge them anyway.
func (g *guard) sameSite(r *http.Request) bool {
	origin, hasOrigin := header(r, "Origin")
	if g.dev && isLoopbackOrigin(origin) {
		return true
	}
	if site, ok := header(r, "Sec-Fetch-Site"); ok && site != "same-origin" && site != "none" {
		return false
	}
	return !hasOrigin || strings.EqualFold(origin, "http://"+r.Host)
}

// header joins repeated values, so a second one can't hide behind the first.
func header(r *http.Request, name string) (string, bool) {
	values := r.Header.Values(name)
	return strings.Join(values, ","), len(values) > 0
}

func isLoopbackOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil || origin != "http://"+u.Host {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

// bodyAllowed: another site can send form and text bodies without asking the
// browser first, so only JSON is read (and multipart for a bundle upload).
func bodyAllowed(r *http.Request) bool {
	if r.ContentLength == 0 {
		return true
	}
	ct, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return false
	}
	return ct == "application/json" || ct == "multipart/form-data" && r.URL.Path == bundleImportPath
}

func (g *guard) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Frame-Options", "DENY")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", contentSecurityPolicy)

		if !g.hostAllowed(r.Host) {
			writeErr(w, http.StatusForbidden, fmt.Errorf("refused: %q is not an address this server is opened by — use the URL 'loadout serve' printed, with the same port (also through a tunnel)", r.Host))
			return
		}
		if origin, _ := header(r, "Origin"); g.dev && isLoopbackOrigin(origin) {
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			h.Add("Vary", "Origin")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		}
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if !g.sameSite(r) {
				writeErr(w, http.StatusForbidden, fmt.Errorf("refused: this request comes from another site — open the web UI at the URL 'loadout serve' printed (for the Vite dev server, run 'loadout serve --dev')"))
				return
			}
		}
		if !bodyAllowed(r) {
			writeErr(w, http.StatusUnsupportedMediaType, fmt.Errorf("send the body as Content-Type: application/json"))
			return
		}
		if !limitBody(w, r) {
			return
		}
		next.ServeHTTP(w, r)
	})
}

// limitBody reads a JSON body up front, because several handlers treat an
// unreadable body as an empty one. Bundle uploads get a larger limit and
// multipart ones are streamed. It answers the request itself on failure.
func limitBody(w http.ResponseWriter, r *http.Request) bool {
	limit := int64(maxJSONBody)
	if r.URL.Path == bundleImportPath {
		limit = maxBundleUploadSize
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
		return true
	}
	raw, err := io.ReadAll(r.Body)
	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		writeErr(w, http.StatusRequestEntityTooLarge, fmt.Errorf("request body is larger than %d MB", limit>>20))
		return false
	} else if err != nil {
		writeErr(w, http.StatusBadRequest, fmt.Errorf("read request body: %w", err))
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(raw))
	return true
}

// URL is the address to open in a browser for a listener, and whether only
// this machine can reach it.
func URL(addr net.Addr) (url string, local bool) {
	ap, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return "http://" + addr.String(), false
	}
	if ap.Addr().IsUnspecified() {
		return fmt.Sprintf("http://localhost:%d", ap.Port()), false
	}
	return "http://" + ap.String(), ap.Addr().IsLoopback()
}

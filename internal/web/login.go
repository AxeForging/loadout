package web

import (
	"crypto/subtle"
	"fmt"
	"net/http"
	"strings"
)

// login answers the API only to someone who has the address 'serve' printed.
// Its last part is a key that is new on every run. It comes after a '#', which
// a browser never sends anywhere; the page keeps it and sends it as a header
// (web/src/session.ts). It is no cookie, because a browser gives those to
// every other server on this machine too.
type login struct{ key string }

func (l login) signedIn(r *http.Request) bool {
	given, _ := header(r, "Authorization")
	return subtle.ConstantTimeCompare([]byte(given), []byte("Bearer "+l.key)) == 1
}

// wrap leaves only the page itself open, which is the same for everyone: it
// says what to do to a browser without the key.
func (l login) wrap(mux *routeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Referrer-Policy", "no-referrer")
		_, route := mux.Handler(r)
		if route == pageRoute && !strings.HasPrefix(r.URL.Path, "/api/") {
			mux.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		if !l.signedIn(r) {
			writeErr(w, http.StatusUnauthorized, fmt.Errorf("not signed in — open the address 'loadout serve' printed when it started; it is new every time"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

package web

import (
	"io"
	"net/http"
	"net/http/httptest"
)

// uiRequest builds a request as the embedded UI sends it to the default
// address.
func uiRequest(method, path string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, path, body)
	req.Host = "127.0.0.1:4600"
	req.Header.Set("Content-Type", "application/json")
	return req
}

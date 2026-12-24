package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestServe(t *testing.T) {
	file := &fstest.MapFile{Data: []byte("x")}
	h := serve(fstest.MapFS{
		"index.html":         {Data: []byte("<!doctype html>home")},
		"_next/static/a.js":  file,
		"_next/static/a.css": file,
		".gitignore":         file,
	})
	for path, want := range map[string]string{
		"/":                   "text/html",
		"/_next/static/a.js":  "text/javascript",
		"/_next/static/a.css": "text/css",
	} {
		w := get(h, path)
		if w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Type"), want) {
			t.Errorf("%s: %d %q", path, w.Code, w.Header().Get("Content-Type"))
		}
	}
	for _, path := range []string{"/nope", "/_next", "/_next/static/", "/.gitignore", "/v1/nope"} {
		if w := get(h, path); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func TestEmbedded(t *testing.T) {
	if w := get(Handler(), "/"); w.Code != 200 || !strings.Contains(w.Body.String(), "<") {
		t.Errorf("/: %d %s", w.Code, w.Body)
	}
}

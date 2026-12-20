package webui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func setup(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "index.html"), []byte("<html>shell</html>"), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "assets"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "assets", "app-abc.js"), []byte("js"), 0o644))
	must(os.WriteFile(filepath.Join(dir, "sw.js"), []byte("sw"), 0o644))
	api := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("api:" + r.Method)) })
	h, err := Handler(dir, api)
	must(err)
	return h
}

func get(h http.Handler, method, path string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec
}

func TestHandler(t *testing.T) {
	h := setup(t)
	cases := []struct {
		method, path, body, cache string
		code                      int
	}{
		{"GET", "/", "shell", "no-cache", 200},
		{"GET", "/assets/app-abc.js", "js", "immutable", 200},
		{"GET", "/sw.js", "sw", "no-cache", 200},
		{"GET", "/some/deep/route", "shell", "no-cache", 200},
		{"GET", "/../../etc/passwd", "shell", "no-cache", 200},
		{"GET", "/api/v1/health", "api:GET", "", 200},
		{"POST", "/api/v1/simulation/start", "api:POST", "", 200},
		{"POST", "/", "", "", 405},
	}
	for _, c := range cases {
		rec := get(h, c.method, c.path)
		if rec.Code != c.code {
			t.Errorf("%s %s: code %d, want %d", c.method, c.path, rec.Code, c.code)
		}
		if c.body != "" && !strings.Contains(rec.Body.String(), c.body) {
			t.Errorf("%s %s: body %q, want %q", c.method, c.path, rec.Body.String(), c.body)
		}
		if c.cache != "" && !strings.Contains(rec.Header().Get("Cache-Control"), c.cache) {
			t.Errorf("%s %s: Cache-Control %q, want %q", c.method, c.path, rec.Header().Get("Cache-Control"), c.cache)
		}
	}
	if got := get(h, "GET", "/").Header().Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("X-Frame-Options = %q", got)
	}
}

func TestHandlerNeedsIndex(t *testing.T) {
	if _, err := Handler(t.TempDir(), http.NotFoundHandler()); err == nil {
		t.Fatal("expected an error for a directory without index.html")
	}
}

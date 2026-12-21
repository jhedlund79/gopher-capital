package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestReadAuth(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") })
	h := requireReadAuth(true, "tok", nil, slog.New(slog.DiscardHandler))(ok)
	get := func(path string, mod func(*http.Request)) int {
		r := httptest.NewRequest(http.MethodGet, path, nil)
		if mod != nil {
			mod(r)
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, r)
		return rr.Code
	}
	if c := get("/api/v1/simulation", nil); c != 401 {
		t.Fatalf("anonymous read: %d", c)
	}
	for _, p := range []string{"/api/v1/health", "/api/v1/auth/local-token", "/", "/assets/app.js"} {
		if c := get(p, nil); c != 200 {
			t.Fatalf("%s should stay open: %d", p, c)
		}
	}
	if c := get("/api/v1/simulation", func(r *http.Request) { r.Header.Set("Authorization", "Bearer tok") }); c != 200 {
		t.Fatalf("bearer: %d", c)
	}
	if c := get("/api/v1/simulation", func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") }); c != 401 {
		t.Fatalf("bad bearer: %d", c)
	}
	if c := get("/api/v1/export/trades.csv", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: sessionValue("tok")}) }); c != 200 {
		t.Fatalf("cookie: %d", c)
	}
	if c := get("/api/v1/simulation", func(r *http.Request) { r.AddCookie(&http.Cookie{Name: SessionCookie, Value: "tok"}) }); c != 401 {
		t.Fatalf("raw token as cookie must fail: %d", c)
	}
	if sessionValue("tok") == "tok" || sessionValue("a") == sessionValue("b") {
		t.Fatal("cookie must not be the token")
	}
	off := requireReadAuth(false, "tok", nil, slog.New(slog.DiscardHandler))(ok)
	rr := httptest.NewRecorder()
	off.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/simulation", nil))
	if rr.Code != 200 {
		t.Fatal("disabled must pass reads")
	}
}

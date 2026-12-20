package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type fakeStore struct {
	pingErr error
	version int
	dirty   bool
}

func (f fakeStore) PingContext(context.Context) error { return f.pingErr }
func (f fakeStore) SchemaVersion(context.Context) (int, bool, error) {
	return f.version, f.dirty, nil
}

type fakeAuditor struct{ actions []string }

func (f *fakeAuditor) RecordSecurityEvent(_ context.Context, action, _ string) {
	f.actions = append(f.actions, action)
}

func newTestHandler(store Store, token string, aud Auditor) http.Handler {
	return NewHandler(Options{
		Store: store, Auditor: aud, APIToken: token, Version: "test",
		TradingMode: "simulation",
		Now:         func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) },
	})
}

func TestHealthOK(t *testing.T) {
	h := newTestHandler(fakeStore{version: 1}, "", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))

	if rr.Code != http.StatusOK {
		t.Fatalf("status %d", rr.Code)
	}
	var body HealthResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := HealthResponse{Status: "ok", Version: "test", Time: "2026-12-20T12:00:00Z", Database: "ok",
		SchemaVersion: 1, TradingMode: "simulation", LiveTradingEnabled: false}
	if body != want {
		t.Errorf("got %+v, want %+v", body, want)
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing security headers")
	}
}

func TestHealthDegraded(t *testing.T) {
	for name, store := range map[string]fakeStore{
		"ping fails": {pingErr: errors.New("boom")},
		"dirty":      {version: 1, dirty: true},
	} {
		t.Run(name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			newTestHandler(store, "", nil).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/health", nil))
			if rr.Code != http.StatusServiceUnavailable {
				t.Fatalf("status %d", rr.Code)
			}
		})
	}
}

func TestUnknownRouteJSON404(t *testing.T) {
	rr := httptest.NewRecorder()
	newTestHandler(fakeStore{}, "", nil).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/nope", nil))
	if rr.Code != http.StatusNotFound || rr.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status %d type %q", rr.Code, rr.Header().Get("Content-Type"))
	}
}

func TestRequireToken(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) })
	cases := []struct {
		name, token, method, auth string
		want                      int
		audited                   bool
	}{
		{"GET needs no token", "secret", http.MethodGet, "", http.StatusNoContent, false},
		{"POST with no token configured", "", http.MethodPost, "Bearer anything", http.StatusForbidden, true},
		{"POST missing header", "secret", http.MethodPost, "", http.StatusUnauthorized, true},
		{"POST wrong token", "secret", http.MethodPost, "Bearer nope", http.StatusUnauthorized, true},
		{"POST wrong scheme", "secret", http.MethodPost, "Basic secret", http.StatusUnauthorized, true},
		{"POST correct token", "secret", http.MethodPost, "Bearer secret", http.StatusNoContent, false},
		{"DELETE correct token", "secret", http.MethodDelete, "Bearer secret", http.StatusNoContent, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			aud := &fakeAuditor{}
			h := RequireToken(tc.token, aud, slog.New(slog.DiscardHandler))(ok)
			req := httptest.NewRequest(tc.method, "/api/v1/x", nil)
			if tc.auth != "" {
				req.Header.Set("Authorization", tc.auth)
			}
			rr := httptest.NewRecorder()
			h.ServeHTTP(rr, req)
			if rr.Code != tc.want {
				t.Errorf("status %d, want %d", rr.Code, tc.want)
			}
			if got := len(aud.actions) > 0; got != tc.audited {
				t.Errorf("audited=%v, want %v", got, tc.audited)
			}
		})
	}
}

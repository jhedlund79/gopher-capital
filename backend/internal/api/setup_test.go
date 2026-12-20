package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSetupStatus(t *testing.T) {
	h := NewHandler(Options{
		Store: fakeStore{version: 1}, Now: func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) },
		Setup: func(context.Context) []SetupStep {
			return []SetupStep{
				{ID: "a", Required: true, OK: true},
				{ID: "b", Required: false, OK: false},
			}
		},
	})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/setup/status", nil))
	if rr.Code != http.StatusOK {
		t.Fatalf("status %d", rr.Code)
	}
	var st SetupStatus
	if err := json.Unmarshal(rr.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Complete || st.AllOK || len(st.Steps) != 2 || st.CheckedAt != "2026-12-20T12:00:00Z" {
		t.Errorf("got %+v", st)
	}
	if Summarize([]SetupStep{{Required: true}}, time.Now()).Complete {
		t.Error("a failing required step must make setup incomplete")
	}
}

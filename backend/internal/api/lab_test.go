package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
)

type fakeLab struct {
	running   bool
	activated []string
	retired   []string
	lastOpts  lab.RunOptions
}

func (f *fakeLab) List(context.Context, lab.Status, int) ([]lab.RuleStrategy, error) {
	return []lab.RuleStrategy{{ID: "rules-a-000001", Status: lab.StatusCandidate}}, nil
}
func (f *fakeLab) Get(_ context.Context, id string) (lab.RuleStrategy, error) {
	if id == "rules-missing-000000" {
		return lab.RuleStrategy{}, lab.ErrNotFound
	}
	return lab.RuleStrategy{ID: id, Status: lab.StatusActive}, nil
}
func (f *fakeLab) ListRuns(context.Context, int) ([]lab.Run, error) { return []lab.Run{}, nil }
func (f *fakeLab) GetRun(_ context.Context, id string) (lab.Run, error) {
	return lab.Run{}, lab.ErrRunNotFound
}
func (f *fakeLab) Current() *lab.Run { return nil }
func (f *fakeLab) StartRun(o lab.RunOptions) (lab.Run, error) {
	if f.running {
		return lab.Run{}, lab.ErrBusy
	}
	f.running, f.lastOpts = true, o
	return lab.Run{ID: "lab_1", Status: "running"}, nil
}
func (f *fakeLab) Cancel() error {
	if !f.running {
		return lab.ErrNotRunning
	}
	f.running = false
	return nil
}
func (f *fakeLab) Activate(_ context.Context, id, by, _ string) error {
	switch id {
	case "rules-missing-000000":
		return lab.ErrNotFound
	case "rules-bad-000000":
		return fmt.Errorf("%w: failed gates", lab.ErrInvalidStatus)
	}
	f.activated = append(f.activated, id+":"+by)
	return nil
}
func (f *fakeLab) Retire(_ context.Context, id, by, _ string) error {
	f.retired = append(f.retired, id+":"+by)
	return nil
}
func (f *fakeLab) Plan(context.Context) (lab.Plan, error) { return lab.Plan{}, lab.ErrNoHistory }
func (f *fakeLab) AIReady() bool                          { return true }
func (f *fakeLab) Model() string                          { return "m" }
func (f *fakeLab) Gates() lab.Gates                       { return lab.DefaultGates() }
func (f *fakeLab) OOSPct() int                            { return 30 }

func TestLabEndpoints(t *testing.T) {
	fl := &fakeLab{}
	h := NewHandler(Options{Store: fakeStore{version: 14}, APIToken: "tok", Lab: &LabOptions{Lab: fl}})
	do := func(method, path, body string, auth bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth {
			req.Header.Set("Authorization", "Bearer tok")
		}
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	rr := do(http.MethodGet, "/api/v1/lab", "", false)
	var ov LabOverview
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &ov) != nil {
		t.Fatalf("overview %d %s", rr.Code, rr.Body)
	}
	if len(ov.Strategies) != 1 || ov.Plan != nil || !strings.Contains(ov.PlanError, "history") || len(ov.Features) == 0 || ov.ScoreRule == "" {
		t.Fatalf("overview %+v", ov)
	}

	// State-changing calls need the token.
	for _, p := range []string{"/api/v1/lab/run", "/api/v1/lab/cancel", "/api/v1/lab/strategies/rules-a-000001/activate", "/api/v1/lab/strategies/rules-a-000001/retire"} {
		if rr := do(http.MethodPost, p, "", false); rr.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token: %d", p, rr.Code)
		}
	}
	if rr := do(http.MethodPost, "/api/v1/lab/run", `{"max":9}`, true); rr.Code != http.StatusBadRequest {
		t.Fatalf("max 9: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/run", "", true); rr.Code != http.StatusAccepted || fl.lastOpts.Trigger != "manual" {
		t.Fatalf("start: %d %+v", rr.Code, fl.lastOpts)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/run", `{"no_ai":true}`, true); rr.Code != http.StatusConflict {
		t.Fatalf("busy: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/cancel", "", true); rr.Code != http.StatusAccepted {
		t.Fatalf("cancel: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/cancel", "", true); rr.Code != http.StatusConflict {
		t.Fatalf("cancel idle: %d", rr.Code)
	}

	if rr := do(http.MethodPost, "/api/v1/lab/strategies/rules-a-000001/activate", `{"reason":"good"}`, true); rr.Code != http.StatusOK || len(fl.activated) != 1 || fl.activated[0] != "rules-a-000001:api" {
		t.Fatalf("activate: %d %v", rr.Code, fl.activated)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/strategies/rules-bad-000000/activate", "", true); rr.Code != http.StatusConflict {
		t.Fatalf("activate rejected: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/strategies/rules-missing-000000/activate", "", true); rr.Code != http.StatusNotFound {
		t.Fatalf("activate missing: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/strategies/momentum/retire", "", true); rr.Code != http.StatusBadRequest {
		t.Fatalf("retire built-in: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/strategies/rules-a-000001/retire", `{"reason":"`+strings.Repeat("x", 301)+`"}`, true); rr.Code != http.StatusBadRequest {
		t.Fatalf("long reason: %d", rr.Code)
	}
	if rr := do(http.MethodPost, "/api/v1/lab/strategies/rules-a-000001/retire", "", true); rr.Code != http.StatusOK || len(fl.retired) != 1 {
		t.Fatalf("retire: %d", rr.Code)
	}
	if rr := do(http.MethodGet, "/api/v1/lab/strategies/rules-missing-000000", "", false); rr.Code != http.StatusNotFound {
		t.Fatalf("get missing: %d", rr.Code)
	}
	if rr := do(http.MethodGet, "/api/v1/lab/runs/lab_x", "", false); rr.Code != http.StatusNotFound {
		t.Fatalf("run missing: %d", rr.Code)
	}
}

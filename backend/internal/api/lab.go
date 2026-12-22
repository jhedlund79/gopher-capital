package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/rules"
)

// Lab is the AI strategy lab (lab.Lab).
type Lab interface {
	List(ctx context.Context, status lab.Status, limit int) ([]lab.RuleStrategy, error)
	Get(ctx context.Context, id string) (lab.RuleStrategy, error)
	ListRuns(ctx context.Context, limit int) ([]lab.Run, error)
	GetRun(ctx context.Context, id string) (lab.Run, error)
	Current() *lab.Run
	StartRun(opts lab.RunOptions) (lab.Run, error)
	Cancel() error
	Activate(ctx context.Context, id, by, reason string) error
	Retire(ctx context.Context, id, by, reason string) error
	Plan(ctx context.Context) (lab.Plan, error)
	AIReady() bool
	Model() string
	Gates() lab.Gates
	OOSPct() int
}

// LabOptions configures the strategy lab endpoints.
type LabOptions struct {
	Lab Lab
}

func (s *server) registerLab(mux *http.ServeMux) {
	if s.o.Lab == nil || s.o.Lab.Lab == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/lab", s.labOverview)
	mux.HandleFunc("GET /api/v1/lab/strategies/{id}", s.labStrategy)
	mux.HandleFunc("GET /api/v1/lab/runs/{id}", s.labRun)
	mux.HandleFunc("POST /api/v1/lab/run", s.labStart)
	mux.HandleFunc("POST /api/v1/lab/cancel", s.labCancel)
	mux.HandleFunc("POST /api/v1/lab/strategies/{id}/activate", s.labActivate)
	mux.HandleFunc("POST /api/v1/lab/strategies/{id}/retire", s.labRetire)
}

// LabOverview is the Strategy lab page's data.
type LabOverview struct {
	Current    *lab.Run           `json:"current"`
	Strategies []lab.RuleStrategy `json:"strategies"` // evaluations without equity curves
	Runs       []lab.Run          `json:"runs"`
	AIReady    bool               `json:"ai_ready"`
	Model      string             `json:"model"`
	Gates      lab.Gates          `json:"gates"`
	ScoreRule  string             `json:"score_rule"`
	OOSPct     int                `json:"oos_pct"`
	Plan       *lab.Plan          `json:"plan"`       // data the next evaluation replays
	PlanError  string             `json:"plan_error"` // why there is no plan
	Features   []string           `json:"features"`   // the rule language's feature whitelist
}

func (s *server) labOverview(w http.ResponseWriter, r *http.Request) {
	l := s.o.Lab.Lab
	ctx := r.Context()
	rs, err := l.List(ctx, "", 200)
	if err != nil {
		s.o.Logger.Error("list rule strategies", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list rule strategies")
		return
	}
	runs, err := l.ListRuns(ctx, 20)
	if err != nil {
		s.o.Logger.Error("list lab runs", "err", err)
		writeError(w, http.StatusInternalServerError, "could not list lab runs")
		return
	}
	for i := range rs { // curves are in GET /lab/strategies/{id}; keep the list small
		if ev := rs[i].Evaluation; ev != nil {
			c := *ev
			c.InSample.Equity, c.OutOfSample.Equity = nil, nil
			rs[i].Evaluation = &c
		}
	}
	out := LabOverview{Current: l.Current(), Strategies: rs, Runs: runs, AIReady: l.AIReady(), Model: l.Model(),
		Gates: l.Gates(), ScoreRule: lab.ScoreRule, OOSPct: l.OOSPct(), Features: rules.FeatureNames()}
	if p, err := l.Plan(ctx); err != nil {
		out.PlanError = err.Error()
	} else {
		out.Plan = &p
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) labStrategy(w http.ResponseWriter, r *http.Request) {
	rs, err := s.o.Lab.Lab.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, lab.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.o.Logger.Error("get rule strategy", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the rule strategy")
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (s *server) labRun(w http.ResponseWriter, r *http.Request) {
	run, err := s.o.Lab.Lab.GetRun(r.Context(), r.PathValue("id"))
	if errors.Is(err, lab.ErrRunNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		s.o.Logger.Error("get lab run", "err", err)
		writeError(w, http.StatusInternalServerError, "could not read the lab run")
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// decodeOptional decodes a small JSON body; an empty body is allowed.
func decodeOptional(w http.ResponseWriter, r *http.Request, v any) error {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (s *server) labStart(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Max  int  `json:"max"`
		NoAI bool `json:"no_ai"`
	}
	if err := decodeOptional(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if body.Max < 0 || body.Max > lab.MaxProposals {
		writeError(w, http.StatusBadRequest, "max must be between 1 and 6")
		return
	}
	run, err := s.o.Lab.Lab.StartRun(lab.RunOptions{Max: body.Max, NoAI: body.NoAI, Trigger: "manual"})
	if errors.Is(err, lab.ErrBusy) {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "strategy", "lab_run_start", map[string]any{"run": run.ID, "max": body.Max, "no_ai": body.NoAI})
	writeJSON(w, http.StatusAccepted, run)
}

func (s *server) labCancel(w http.ResponseWriter, r *http.Request) {
	if err := s.o.Lab.Lab.Cancel(); errors.Is(err, lab.ErrNotRunning) {
		writeError(w, http.StatusConflict, err.Error())
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "strategy", "lab_run_cancel", map[string]any{})
	writeJSON(w, http.StatusAccepted, map[string]bool{"cancelling": true})
}

func (s *server) labActivate(w http.ResponseWriter, r *http.Request) {
	s.labLifecycle(w, r, "activate", s.o.Lab.Lab.Activate)
}

func (s *server) labRetire(w http.ResponseWriter, r *http.Request) {
	s.labLifecycle(w, r, "retire", s.o.Lab.Lab.Retire)
}

func (s *server) labLifecycle(w http.ResponseWriter, r *http.Request, action string, fn func(ctx context.Context, id, by, reason string) error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := decodeOptional(w, r, &body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	reason := strings.TrimSpace(body.Reason)
	if len(reason) > 300 {
		writeError(w, http.StatusBadRequest, "reason is limited to 300 characters")
		return
	}
	id := r.PathValue("id")
	if !rules.IsRuleID(id) || len(id) > 40 {
		writeError(w, http.StatusBadRequest, "not a rule strategy ID")
		return
	}
	err := fn(r.Context(), id, "api", reason)
	switch {
	case errors.Is(err, lab.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
		return
	case errors.Is(err, lab.ErrNotEvaluated), errors.Is(err, lab.ErrInvalidStatus):
		writeError(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		s.o.Logger.Error("rule strategy "+action, "id", id, "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "strategy", "rule_strategy_"+action, map[string]any{"strategy": id, "reason": reason})
	rs, err := s.o.Lab.Lab.Get(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not read the rule strategy")
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

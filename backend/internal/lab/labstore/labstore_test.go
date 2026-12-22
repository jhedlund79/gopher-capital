package labstore

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func TestLabStoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s := New(db)
	specs, _ := lab.SeedSpecs()
	now := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	for i, sp := range specs[:2] {
		r := lab.RuleStrategy{ID: sp.ID(), SpecHash: sp.Hash(), Name: sp.Name, Spec: sp, Status: lab.StatusCandidate,
			Source: "lab:seed", CreatedAt: now.Add(time.Duration(i) * time.Second), UpdatedAt: now}
		if ok, err := s.InsertRule(ctx, r); err != nil || !ok {
			t.Fatalf("insert %v %v", ok, err)
		}
		if ok, err := s.InsertRule(ctx, r); err != nil || ok {
			t.Fatalf("duplicate insert %v %v", ok, err)
		}
	}
	if _, err := s.GetRule(ctx, "rules-none-000000"); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("missing: %v", err)
	}
	ev := lab.Evaluation{StrategyID: specs[1].ID(), Score: 4.5, Passed: true, EvaluatedAt: now}
	if err := s.SaveEvaluation(ctx, specs[1].ID(), ev, lab.StatusCandidate, "ok"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetStatus(ctx, specs[0].ID(), "bogus", ""); err == nil {
		t.Fatal("bogus status accepted")
	}
	if err := s.SetStatus(ctx, "rules-none-000000", lab.StatusActive, ""); !errors.Is(err, lab.ErrNotFound) {
		t.Fatalf("set status missing: %v", err)
	}
	list, err := s.ListRules(ctx, "", 10)
	if err != nil || len(list) != 2 || list[0].ID != specs[1].ID() || list[0].Score == nil || *list[0].Score != 4.5 ||
		list[0].Evaluation == nil || !list[0].Evaluation.Passed || list[1].Score != nil {
		t.Fatalf("list %v %+v", err, list)
	}
	if r, ok, err := s.RuleByHash(ctx, specs[0].Hash()); err != nil || !ok || r.Spec.Hash() != specs[0].Hash() {
		t.Fatalf("by hash %v %v", ok, err)
	}
	if act, _ := s.ListRules(ctx, lab.StatusActive, 10); len(act) != 0 {
		t.Fatal("status filter")
	}

	run := lab.Run{ID: "lab_1", Trigger: "manual", Status: "running", StartedAt: now, Candidates: []lab.RunCandidate{}, Notes: []string{},
		Attempts: []lab.Attempt{{N: 1, Prompt: "p", Response: "r"}}}
	if err := s.SaveRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	fin := now.Add(time.Minute)
	run.Status, run.FinishedAt = "done", &fin
	if err := s.SaveRun(ctx, run); err != nil {
		t.Fatal(err)
	}
	runs, err := s.ListRuns(ctx, 5)
	if err != nil || len(runs) != 1 || runs[0].Status != "done" || runs[0].Attempts != nil {
		t.Fatalf("runs %v %+v", err, runs)
	}
	if got, err := s.GetRun(ctx, "lab_1"); err != nil || len(got.Attempts) != 1 {
		t.Fatalf("get run %v %+v", err, got)
	}
	if _, err := s.GetRun(ctx, "lab_x"); !errors.Is(err, lab.ErrRunNotFound) {
		t.Fatalf("missing run %v", err)
	}

	m := db.Market()
	start := time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC)
	_ = m.EnsureSymbol(ctx, "AAPL")
	bars := []market.Bar{}
	for i := range 3 {
		bars = append(bars, market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: start.Add(time.Duration(i) * 5 * time.Minute),
			Open: 10, High: 11, Low: 9, Close: 10, Volume: 100, Feed: market.FeedIEX})
	}
	if err := m.SaveBars(ctx, bars, start); err != nil {
		t.Fatal(err)
	}
	cov, err := s.BarCoverage(ctx, "5Min")
	if err != nil || len(cov) != 1 || cov[0].Bars != 3 || !cov[0].First.Equal(start) || !cov[0].Last.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("coverage %v %+v", err, cov)
	}
}

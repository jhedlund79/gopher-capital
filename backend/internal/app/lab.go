package app

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab"
	"github.com/jhedlund79/gopher-capital/backend/internal/lab/labstore"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// buildLab wires the AI strategy lab (internal/lab) and registers the
// active rule strategies with the strategy manager, so the scanner, the
// simulation and backtests see them from the first scan. It runs after
// buildBacktest (it shares the backtest context and configuration).
func (a *App) buildLab(ctx context.Context) error {
	store := labstore.New(a.db)
	bts := backtestStore{a.db.Backtests()}
	a.lab = lab.New(a.btCtx, lab.Config{
		Store: store, Registry: a.strats, Source: a.market,
		NewScratch: func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		BaseConfig: a.backtestConfig,
		Coverage: func(ctx context.Context) ([]lab.Coverage, error) {
			return store.BarCoverage(ctx, a.cfg.MarketTimeframe)
		},
		Universe:        a.symbols,
		SaveBacktest:    bts.SaveResult,
		RecentBacktests: a.recentBacktests,
		AI:              &lab.AISource{Provider: a.aiProvider, Model: a.analyzer.Model, NumCtx: a.analyzer.NumCtx},
		// The lab asks the model only when AI is switched on in Settings.
		AIEnabled: a.analyzer.Enabled,
		Audit:     a.audit,
		Logger:    a.log.With("component", "lab"),
	})
	return a.lab.LoadActive(ctx)
}

// recentBacktests returns the newest user backtests (not the lab's own
// replays, which the lab summarises itself) for the lab prompt.
func (a *App) recentBacktests(ctx context.Context, n int) ([]backtest.Summary, error) {
	raw, err := a.db.Backtests().List(ctx, 50)
	if err != nil {
		return nil, err
	}
	out := make([]backtest.Summary, 0, n)
	for _, r := range raw {
		var s backtest.Summary
		if json.Unmarshal(r, &s) != nil || strings.HasPrefix(s.Name, "Lab · ") {
			continue
		}
		if out = append(out, s); len(out) >= n {
			break
		}
	}
	return out, nil
}

package app

import (
	"context"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/longterm"
)

// buildLongterm wires the long-term picks (D-058): adjusted daily history
// from Alpaca, headlines from the Alpaca news feed, and the local AI as an
// optional news scorer. Research only: it has no broker and places nothing.
func (a *App) buildLongterm(ctx context.Context) {
	o := longterm.Options{Base: a.btCtx, Store: a.db.Longterm(), Logger: a.log.With("component", "longterm")}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Calendar = a.market, a.market.Calendar
		if np, ok := a.market.News(); ok {
			o.News = np
		}
	}
	if a.aiProvider != nil {
		o.Scorer = longterm.AIScorer{P: a.aiProvider, Model: a.analyzer.Model, NumCtx: a.analyzer.NumCtx(), Timeout: 2 * time.Minute}
	}
	a.longterm = longterm.New(ctx, o)
}

// longtermLoop keeps the long-term paper portfolio up to date (D-062). It
// works outside trading hours and never touches the trading session.
func (a *App) longtermLoop(ctx context.Context) {
	if a.longterm == nil {
		return
	}
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		a.longterm.Tick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

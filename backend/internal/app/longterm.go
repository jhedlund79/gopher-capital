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
		o.Data = a.market
		if np, ok := a.market.News(); ok {
			o.News = np
		}
	}
	if a.aiProvider != nil {
		o.Scorer = longterm.AIScorer{P: a.aiProvider, Model: a.analyzer.Model, NumCtx: a.analyzer.NumCtx(), Timeout: 2 * time.Minute}
	}
	a.longterm = longterm.New(ctx, o)
}

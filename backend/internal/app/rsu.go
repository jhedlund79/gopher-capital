package app

import (
	"context"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/rsu"
)

// buildRSU wires the company stock tracker (D-069). From outside it only gets
// the stock's daily closing price and splits; what the owner enters stays in the
// database and is never given to the alerts or the local AI.
func (a *App) buildRSU() {
	var data rsu.Data
	if a.cfg.AlpacaConfigured() {
		data = a.market
	}
	a.rsu = rsu.New(a.db.RSU(), data, nil, a.log.With("component", "rsu"))
	if sp, ok := a.market.Splits(); ok && data != nil {
		a.rsu.Splits = sp.Splits
	}
}

func (a *App) rsuLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		a.rsu.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

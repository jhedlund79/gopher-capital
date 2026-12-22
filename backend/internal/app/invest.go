package app

import (
	"context"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/invest"
)

// buildInvest wires the owner's paper portfolios (D-070). Virtual money with
// their own ledger: no broker, no orders, nothing shared with the 30-day run.
// When they cannot be loaded, trading goes on without them.
func (a *App) buildInvest(ctx context.Context) {
	o := invest.Options{Store: a.db.Invest(), Logger: a.log.With("component", "portfolios"), Calendar: a.market.StoredCalendar,
		Picks: func() (out []string) {
			if r := a.longterm.View().Ranking; r != nil {
				for _, c := range r.Top {
					out = append(out, c.Symbol)
				}
			}
			return out
		}}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Sync, o.Quotes = a.market, a.market.Calendar, a.market.RefreshQuotes
	}
	s, err := invest.New(ctx, o)
	if err != nil {
		a.log.Error("paper portfolios are off", "err", err)
		return
	}
	a.invest = s
}

func (a *App) investLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		c, cancel := context.WithTimeout(ctx, 5*time.Minute)
		a.invest.Tick(c)
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

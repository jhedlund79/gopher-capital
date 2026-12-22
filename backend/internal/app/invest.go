package app

import (
	"context"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/invest"
)

// buildInvest wires the owner's paper portfolios (D-070). Virtual money with
// their own ledger: no broker, no orders, nothing shared with the 30-day run.
func (a *App) buildInvest(ctx context.Context) (err error) {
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
		o.Data, o.Sync = a.market, a.market.Calendar
	}
	a.invest, err = invest.New(ctx, o)
	return err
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

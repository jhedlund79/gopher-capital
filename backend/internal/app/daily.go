package app

import (
	"context"
	"encoding/json"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// buildDaily wires the daily strategies on free data (D-067). Research with
// virtual money: they have no broker and place nothing.
func (a *App) buildDaily(ctx context.Context) {
	monthly := money.Nearest(a.cfg.MarketDataMonthlyCost)
	o := daily.Options{Base: a.btCtx, Store: a.db.Daily(), MonthlyData: monthly, Logger: a.log.With("component", "daily"),
		Intraday: func(ctx context.Context) (*daily.Intraday, error) {
			return LongestIntraday(ctx, a.db.Backtests(), monthly)
		}}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Calendar = a.market, a.market.Calendar
	}
	a.daily = daily.New(ctx, o)
}

// LongestIntraday picks the saved backtest of the current strategies that
// covers the most trading days (the newest of equals), or nil.
func LongestIntraday(ctx context.Context, st *storage.BacktestStore, monthly money.Cents) (*daily.Intraday, error) {
	list, err := st.List(ctx, 500) // newest first
	if err != nil {
		return nil, err
	}
	var best *backtest.Summary
	for _, raw := range list {
		var x backtest.Summary
		if err := json.Unmarshal(raw, &x); err != nil {
			return nil, err
		}
		if x.Metrics.StartingCapital > 0 && (best == nil || x.Metrics.Sessions > best.Metrics.Sessions) {
			best = &x
		}
	}
	if best == nil {
		return nil, nil
	}
	from, err := time.Parse(time.DateOnly, best.From)
	if err != nil {
		return nil, err
	}
	to, err := time.Parse(time.DateOnly, best.To)
	if err != nil {
		return nil, err
	}
	m := best.Metrics
	months := (to.Sub(from).Hours()/24 + 1) / (365.25 / 12)
	cost := money.Cents(math.Round(float64(monthly) * months))
	return &daily.Intraday{RunID: best.ID, StrategyID: best.StrategyID, From: best.From, To: best.To, Sessions: m.Sessions, Trades: m.Trades,
		Capital: m.StartingCapital, NetPnL: m.NetPnL, DataCost: cost,
		Return:          float64(m.NetPnL) / float64(m.StartingCapital),
		ReturnAfterData: float64(m.NetPnL-cost) / float64(m.StartingCapital)}, nil
}

// dailyLoop keeps the daily strategy's paper run up to date, outside trading
// hours.
func (a *App) dailyLoop(ctx context.Context) {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for {
		a.daily.Tick()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

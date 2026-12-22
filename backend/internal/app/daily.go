package app

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/reports"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// buildDaily wires the daily strategies on free data (D-067). Research with
// virtual money: they have no broker and place nothing.
func (a *App) buildDaily(ctx context.Context) {
	monthly := money.Nearest(a.cfg.MarketDataMonthlyCost)
	o := daily.Options{Base: a.btCtx, Store: a.db.Daily(), MonthlyData: monthly, Logger: a.log.With("component", "daily"),
		Intraday: func(ctx context.Context) (*daily.Intraday, error) {
			id, hash, err := backtest.Identity(a.backtestConfig())
			if err != nil {
				return nil, err
			}
			return LongestIntraday(ctx, a.db.Backtests(), a.settings.Symbols(), id, hash, monthly)
		}}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Calendar = a.market, a.market.Calendar
	}
	a.daily = daily.New(ctx, o)
}

// LongestIntraday picks the saved backtest of the current strategies that
// covers the most trading days (the newest of equals), or nil. Only runs on
// exactly the configured symbols and with the strategies and parameters named
// by id and hash count: one on a single stock says nothing about the strategy
// as it trades. An empty id takes those of the newest such run.
func LongestIntraday(ctx context.Context, st *storage.BacktestStore, symbols []string, id, hash string, monthly money.Cents) (*daily.Intraday, error) {
	list, err := st.List(ctx, 500) // newest first
	if err != nil {
		return nil, err
	}
	want := symbolSet(symbols)
	var best *backtest.Summary
	for _, raw := range list {
		var x backtest.Summary
		if err := json.Unmarshal(raw, &x); err != nil {
			return nil, err
		}
		if x.Profile != "" || x.Metrics.StartingCapital <= 0 || !maps.Equal(symbolSet(x.Symbols), want) {
			continue
		}
		if id == "" {
			id, hash = x.StrategyID, x.ParamsHash
		}
		if x.StrategyID == id && x.ParamsHash == hash && (best == nil || x.Metrics.Sessions > best.Metrics.Sessions) {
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
	cost := money.Cents(math.Round(float64(reports.DataShare(monthly, m.StartingCapital)) * months))
	return &daily.Intraday{RunID: best.ID, StrategyID: best.StrategyID, From: best.From, To: best.To, Sessions: m.Sessions, Trades: m.Trades,
		Capital: m.StartingCapital, NetPnL: m.NetPnL, DataCost: cost,
		Return:          float64(m.NetPnL) / float64(m.StartingCapital),
		ReturnAfterData: float64(m.NetPnL-cost) / float64(m.StartingCapital)}, nil
}

func symbolSet(symbols []string) map[string]bool {
	m := make(map[string]bool, len(symbols))
	for _, s := range symbols {
		m[s] = true
	}
	return m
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

package app

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"slices"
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
			return LongestIntraday(ctx, a.db.Backtests(), a.settings.Symbols(), id, hash, money.FromDollars(int64(a.cfg.SimulationStartingCapital)), monthly)
		}}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Calendar = a.market, a.market.Calendar
	}
	a.daily = daily.New(ctx, o)
}

// LongestIntraday picks the saved backtest of the current strategies that
// covers the most trading days (the newest of equals), or nil. Only runs on
// exactly the configured symbols and with the strategies and parameters named
// by id and hash count, with the configured capital (the limits are in dollars)
// and with prices for the whole range, and without the AI review: anything else says nothing about the
// strategy as it trades. An empty id takes those of the newest such run.
func LongestIntraday(ctx context.Context, st *storage.BacktestStore, symbols []string, id, hash string, capital, monthly money.Cents) (*daily.Intraday, error) {
	list, err := st.List(ctx, 500) // newest first
	if err != nil {
		return nil, err
	}
	want := symbolSet(symbols)
	var fits []backtest.Summary
	for _, raw := range list {
		var x backtest.Summary
		if err := json.Unmarshal(raw, &x); err != nil {
			return nil, err
		}
		if x.Profile != "" || x.Metrics.AIGate != nil || x.Metrics.StartingCapital <= 0 || x.Metrics.StartingCapital != capital || !maps.Equal(symbolSet(x.Symbols), want) {
			continue
		}
		if id == "" {
			id, hash = x.StrategyID, x.ParamsHash
		}
		if x.StrategyID == id && x.ParamsHash == hash {
			fits = append(fits, x)
		}
	}
	slices.SortStableFunc(fits, func(a, b backtest.Summary) int { return b.Metrics.Sessions - a.Metrics.Sessions })
	var best *backtest.Summary
	for i := range fits {
		ok, err := hasPrices(ctx, st, fits[i].ID)
		if err != nil {
			return nil, err
		}
		if ok {
			best = &fits[i]
			break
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

// hasPrices reports whether every symbol of a saved run could be evaluated
// for nearly all of its range. Runs without price history are saved too.
func hasPrices(ctx context.Context, st *storage.BacktestStore, id string) (bool, error) {
	raw, err := st.Get(ctx, id)
	if err != nil {
		return false, err
	}
	var r struct {
		Request struct {
			Symbols []string `json:"symbols"`
		} `json:"request"`
		Diagnostics map[string]backtest.SymbolDiag `json:"diagnostics"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return false, err
	}
	for _, s := range r.Request.Symbols {
		if d := r.Diagnostics[s]; d.Scans == 0 || float64(d.Evaluated) < 0.8*float64(d.Scans) {
			return false, nil
		}
	}
	return true, nil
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

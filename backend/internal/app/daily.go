package app

import (
	"context"
	"encoding/json"
	"maps"
	"math"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

// buildDaily wires the daily strategies on free data (D-067). Research with
// virtual money: they have no broker and place nothing.
func (a *App) buildDaily(ctx context.Context) {
	monthly := money.Nearest(a.cfg.MarketDataMonthlyCost)
	o := daily.Options{Base: a.btCtx, Store: a.db.Daily(), MonthlyData: monthly, Symbols: a.settings.Symbols, Logger: a.log.With("component", "daily"),
		Intraday: func(ctx context.Context) (*daily.Intraday, error) {
			cfg := a.backtestConfig()
			rules := RunRules{Timeframe: cfg.Timeframe, EODExit: cfg.EODExitMinutes, Limits: cfg.Limits, Regime: backtest.DescribeRegime(cfg.Regime), Costs: map[string]float64{
				"slippage_bps": cfg.Execution.SlippageBps, "sell_fee_bps": cfg.Execution.SellFeeBps, "commission_cents": float64(cfg.Execution.CommissionCents)}}
			id, hash, err := backtest.Identity(cfg)
			if err != nil {
				return nil, err
			}
			return LongestIntraday(ctx, a.db.Backtests(), a.settings.Symbols(), id, hash, &rules, money.FromDollars(int64(a.cfg.SimulationStartingCapital)), monthly)
		}}
	if a.cfg.AlpacaConfigured() {
		o.Data, o.Calendar = a.market, a.market.Calendar
	}
	a.daily = daily.New(ctx, o)
}

// RunRules are the settings a backtest ran under besides its strategies.
type RunRules struct {
	Timeframe market.Timeframe
	EODExit   int // minutes before the close
	Limits    risk.Limits
	Regime    string // the market filter, as in the run's assumptions
	// Costs are today's, by their names in the assumptions. A run may have
	// had higher ones, but not lower: slippage follows the real fills.
	Costs map[string]float64
}

// LongestIntraday picks the saved backtest of the current strategies that
// covers the most trading days (the newest of equals), or nil. Only runs on
// exactly the configured symbols and with the strategies and parameters named
// by id and hash count, with the configured capital (the limits are in dollars)
// and with prices for the whole range, and without the AI review: anything else says nothing about the
// strategy as it trades. So do runs under other rules, and those from before
// the cost model of D-065. An empty id or nil rules take those of the newest
// such run.
func LongestIntraday(ctx context.Context, st *storage.BacktestStore, symbols []string, id, hash string, rules *RunRules, capital, monthly money.Cents) (*daily.Intraday, error) {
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
	var best *backtest.Summary
	for i := range fits { // newest first, so the first of equals stays
		r, err := loadRun(ctx, st, fits[i].ID)
		if err != nil {
			return nil, err
		}
		if !r.usable() {
			continue
		}
		regime, _ := r.Assumptions["market_regime"].(string)
		eod, _ := r.Assumptions["eod_exit_minutes"].(float64)
		if rules == nil {
			rules = &RunRules{Timeframe: r.Timeframe, EODExit: int(eod), Limits: r.Limits, Regime: regime, Costs: map[string]float64{}}
			for _, name := range []string{"slippage_bps", "sell_fee_bps", "commission_cents"} {
				if c, ok := r.Assumptions[name].(float64); ok {
					rules.Costs[name] = c
				}
			}
		}
		if r.Timeframe != rules.Timeframe || int(eod) != rules.EODExit {
			continue
		}
		if activeLimits(r.Limits) == activeLimits(rules.Limits) && regime == rules.Regime && r.costsAtLeast(rules.Costs) && (best == nil || fits[i].Metrics.Sessions > best.Metrics.Sessions) {
			best = &fits[i]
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

// savedRun is what a saved backtest says about how it was made.
type savedRun struct {
	Request struct {
		Symbols []string `json:"symbols"`
	} `json:"request"`
	Timeframe   market.Timeframe               `json:"timeframe"`
	Limits      risk.Limits                    `json:"limits"`
	Assumptions map[string]any                 `json:"assumptions"`
	Diagnostics map[string]backtest.SymbolDiag `json:"diagnostics"`
}

func loadRun(ctx context.Context, st *storage.BacktestStore, id string) (r savedRun, err error) {
	raw, err := st.Get(ctx, id)
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(raw, &r)
}

func (r savedRun) costsAtLeast(costs map[string]float64) bool {
	for name, now := range costs {
		if was, ok := r.Assumptions[name].(float64); !ok || was < now-0.5 { // half a basis point is noise
			return false
		}
	}
	return true
}

// usable reports whether the run has the costs of D-065 and every symbol
// could be evaluated for nearly all of its range. Runs without price history
// are saved too.
func (r savedRun) usable() bool {
	if _, ok := r.Assumptions["spread_bps_average"]; !ok {
		return false
	}
	for _, s := range r.Request.Symbols {
		if d := r.Diagnostics[s]; d.Scans == 0 || float64(d.Evaluated) < 0.8*float64(d.Scans) {
			return false
		}
	}
	return true
}

// activeLimits clears the settings of rules that are off.
func activeLimits(l risk.Limits) risk.Limits {
	if !l.RisingStop {
		l.RisingStopStartR, l.RisingStopDistanceR = 0, 0
	}
	if !l.LimitSimilar {
		l.MaxCorrelation = 0
	}
	return l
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

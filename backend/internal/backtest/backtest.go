// Package backtest replays stored historical bars through the same
// strategy, scanner, risk engine and simulated broker used by the forward
// simulation, on a simulated clock, in a scratch database. Results are
// deterministic for the same data, parameters and execution assumptions.
package backtest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/performance"
	"github.com/jhedlund79/gopher-capital/backend/internal/regime"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
	"github.com/jhedlund79/gopher-capital/backend/internal/scanner"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Source is the read-only historical data the backtest uses.
type Source interface {
	StoredCalendar(ctx context.Context, from, to time.Time) (*market.Calendar, error)
	StoredBars(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
	Feed() market.Feed
	ValidationConfig() market.ValidationConfig
}

// FeedSource is a Source that can also read bars stored under another feed
// (the history feed, normally SIP).
type FeedSource interface {
	StoredBarsFeed(ctx context.Context, feed market.Feed, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
}

// Scratch is a throwaway book (normally a temporary SQLite database).
type Scratch interface {
	Simulation() simulation.Store
	SaveSignal(ctx context.Context, s strategy.Signal) (bool, error)
	EnsureStrategy(ctx context.Context, st strategy.Strategy, defaults map[string]json.RawMessage) error
	Close() error
}

// Config holds everything that defines a run besides the date range.
type Config struct {
	// Strategy is the single strategy to replay when Strategies is empty
	// (kept for older callers).
	Strategy strategy.Strategy
	// Strategies are the strategies a request may select from, in
	// evaluation order; Default are the IDs used when a request selects none.
	Strategies      []strategy.Strategy
	Default         []string
	Timeframe       market.Timeframe
	Limits          risk.Limits
	Execution       sim.Config
	StartingCapital money.Cents
	EODExitMinutes  int
	// QuoteSpreadBps is the least full bid/ask spread assumed around each
	// bar close (default 10 bps), since historical quotes are not replayed.
	// Stocks whose bars show a wider spread get the wider one (spread.go).
	QuoteSpreadBps    float64
	FallbackSpreadBps float64
	HistorySessions   int
	Logger            *slog.Logger
	// HistoryFeed, if set and the source is a FeedSource, is preferred over
	// the source's live feed when every symbol has bars stored for it.
	HistoryFeed market.Feed
	// Notes are added to the result's warnings (e.g. a feed fallback).
	Notes []string
	// RunID, if set, is used as the result ID (otherwise one is generated).
	RunID string
	// Progress, if set, is called after each replayed session.
	Progress func(done, total int)
	// Splits, if set, lists stock splits with an ex-date in [from, to]
	// (exchange dates), so stored unadjusted bars can be restated.
	Splits func(ctx context.Context, symbols []string, from, to string) ([]market.Split, error)
	// AIGate, if set, replays stored local-AI reviews: for each entry signal
	// it returns the stored verdict by signal UID (found=false when no review
	// was stored). It must never call a model. Signals without a stored
	// review are decided by the strategy and risk rules alone.
	AIGate func(uid string) (allowed bool, reason string, found bool)
	// Regime, if set and enabled, applies the market-regime filter with the
	// same function as the live simulation, on stored daily and intraday
	// index bars visible at each simulated moment.
	Regime *regime.Config
	// NoCosts replays without spread, slippage, commission and fees, to see
	// whether the strategies earn anything before costs (D-079). It is not
	// part of a Request, so the API, the comparisons, the autopilot and the
	// strategy lab cannot ask for it, and such a run is never saved.
	NoCosts bool
}

// AIGateStats counts how stored AI reviews affected a gated run.
type AIGateStats struct {
	Reviewed int `json:"reviewed"` // entry signals with a stored review
	Vetoed   int `json:"vetoed"`   // of those, entries the review blocked
	Missing  int `json:"missing"`  // entry signals with no stored review (strategy decides)
}

// Request selects what to replay.
type Request struct {
	Name    string   `json:"name"`
	Symbols []string `json:"symbols"`
	From    string   `json:"from"` // exchange date YYYY-MM-DD, inclusive
	To      string   `json:"to"`   // inclusive
	// StartingCapitalCents overrides the configured starting capital (0 = default).
	StartingCapitalCents money.Cents `json:"starting_capital_cents,omitempty"`
	// Strategies selects which strategies to replay together (empty = the
	// currently enabled ones). One shared book and risk engine either way.
	Strategies []string `json:"strategies,omitempty"`
	// ScaleLimits scales the dollar risk limits (exposure, position value,
	// risk per trade, daily loss) by StartingCapital / configured capital, so
	// a larger account trades proportionally larger.
	ScaleLimits bool `json:"scale_limits,omitempty"`
	// Profile selects a risk-appetite preset (conservative, balanced,
	// aggressive); empty uses the current settings and strategy parameters.
	Profile string `json:"profile,omitempty"`
}

// Capital limits for a backtest request.
const (
	MinCapital money.Cents = 100_00        // $100
	MaxCapital money.Cents = 10_000_000_00 // $10,000,000
)

// MaxSymbols caps one run's universe.
const MaxSymbols = 20

// Validate checks the request shape (dates, range, symbols).
func (r Request) Validate() error {
	from, err := time.ParseInLocation(time.DateOnly, r.From, market.Exchange)
	if err != nil {
		return fmt.Errorf("from must be YYYY-MM-DD: %w", err)
	}
	to, err := time.ParseInLocation(time.DateOnly, r.To, market.Exchange)
	if err != nil {
		return fmt.Errorf("to must be YYYY-MM-DD: %w", err)
	}
	if to.Before(from) {
		return errors.New("to is before from")
	}
	if to.Sub(from) > 400*24*time.Hour {
		return errors.New("range is limited to about 13 months")
	}
	if len(r.Symbols) == 0 {
		return errors.New("at least one symbol required")
	}
	if len(r.Symbols) > MaxSymbols {
		return fmt.Errorf("at most %d symbols", MaxSymbols)
	}
	if r.StartingCapitalCents != 0 && (r.StartingCapitalCents < MinCapital || r.StartingCapitalCents > MaxCapital) {
		return fmt.Errorf("starting capital must be between %s and %s", MinCapital, MaxCapital)
	}
	if len(r.Profile) > 32 {
		return errors.New("profile name is too long")
	}
	if len(r.Name) > 100 {
		return errors.New("name is limited to 100 characters")
	}
	for _, s := range r.Symbols {
		if !validSymbol(s) {
			return fmt.Errorf("invalid symbol %q", s)
		}
	}
	if len(r.Strategies) > 5 {
		return errors.New("at most 5 strategies")
	}
	seen := map[string]bool{}
	for _, id := range r.Strategies {
		if id == "" || len(id) > 40 || seen[id] {
			return fmt.Errorf("invalid or duplicate strategy %q", id)
		}
		seen[id] = true
	}
	return nil
}

// selectStrategies resolves the request's strategy selection.
func selectStrategies(cfg Config, ids []string) ([]strategy.Strategy, error) {
	avail := cfg.Strategies
	if len(avail) == 0 && cfg.Strategy != nil {
		avail = []strategy.Strategy{cfg.Strategy}
	}
	if len(avail) == 0 {
		return nil, errors.New("strategy required")
	}
	if len(ids) == 0 {
		ids = cfg.Default
	}
	if len(ids) == 0 {
		return avail[:1], nil
	}
	var out []strategy.Strategy
	for _, id := range ids {
		found := false
		for _, s := range avail {
			if s.ID() == id {
				found = true
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown strategy %q", id)
		}
	}
	for _, s := range avail { // evaluation order is fixed, not request order
		for _, id := range ids {
			if s.ID() == id {
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func validSymbol(s string) bool {
	if s == "" || len(s) > 10 {
		return false
	}
	for _, c := range s {
		if !(c >= 'A' && c <= 'Z' || c == '.') {
			return false
		}
	}
	return true
}

// EquityPoint is one point of the equity curve.
type EquityPoint struct {
	Time   time.Time   `json:"time"`
	Equity money.Cents `json:"equity_cents"`
}

// Metrics summarizes a run.
type Metrics struct {
	StartingCapital  money.Cents            `json:"starting_capital_cents"`
	FinalEquity      money.Cents            `json:"final_equity_cents"`
	NetPnL           money.Cents            `json:"net_pnl_cents"`
	ReturnPct        float64                `json:"return_pct"`
	Trades           int                    `json:"trades"`
	Wins             int                    `json:"wins"`
	Losses           int                    `json:"losses"`
	WinRate          float64                `json:"win_rate"`
	AvgWin           money.Cents            `json:"avg_win_cents"`
	AvgLoss          money.Cents            `json:"avg_loss_cents"`
	ProfitFactor     float64                `json:"profit_factor"` // gross wins / gross losses (0 if no losses)
	Expectancy       money.Cents            `json:"expectancy_cents"`
	MaxDrawdown      money.Cents            `json:"max_drawdown_cents"`
	MaxDrawdownPct   float64                `json:"max_drawdown_pct"`
	Fees             money.Cents            `json:"fees_cents"`
	Signals          int                    `json:"signals"`
	EntriesRejected  int                    `json:"entries_rejected"`
	RejectionReasons map[string]int         `json:"rejection_reasons"`
	ExitReasons      map[string]int         `json:"exit_reasons"`
	BySymbol         map[string]money.Cents `json:"pnl_by_symbol_cents"`
	ByStrategy       []performance.Group    `json:"by_strategy"` // closed trades by the strategy that opened them
	Sessions         int                    `json:"sessions"`
	HaltedDays       int                    `json:"halted_days"`
	BuyHoldReturnPct float64                `json:"buy_hold_return_pct"` // equal-weight, no costs
	BuyHoldPnL       money.Cents            `json:"buy_hold_pnl_cents"`
	// AIGate is set only for runs that replayed stored AI reviews.
	AIGate *AIGateStats `json:"ai_gate,omitempty"`
}

// Result is a complete, reproducible run record.
type Result struct {
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	CreatedAt   time.Time        `json:"created_at"`
	Request     Request          `json:"request"`
	Timeframe   market.Timeframe `json:"timeframe"`
	Feed        market.Feed      `json:"feed"`
	StrategyID  string           `json:"strategy_id"` // IDs joined with "+" when several ran together
	StrategyVer int              `json:"strategy_version"`
	ParamsHash  string           `json:"params_hash"`
	Params      any              `json:"params"` // the params struct, or id → params when several ran
	// Strategies lists each replayed strategy with its version and params.
	Strategies  []StrategyRun  `json:"strategies"`
	Limits      risk.Limits    `json:"limits"`
	Assumptions map[string]any `json:"assumptions"`
	Metrics     Metrics        `json:"metrics"`
	Trades      []broker.Trade `json:"trades"`
	Equity      []EquityPoint  `json:"equity"`
	Warnings    []string       `json:"warnings"`
	// Diagnostics explains what the scanner saw per symbol.
	Diagnostics map[string]SymbolDiag `json:"diagnostics"`
	// BuyHold is each stock's own move; Benchmark is an equal-weight
	// buy-and-hold curve of the same symbols with the same capital.
	BuyHold     map[string]BuyHold `json:"buy_hold"`
	Benchmark   []EquityPoint      `json:"benchmark"`
	DurationMs  int64              `json:"duration_ms"`
	Fingerprint string             `json:"fingerprint"` // hash of inputs + data, for reproducibility checks
	// dataWarnings are the Warnings about the data, not about the outcome.
	dataWarnings []string
}

// StrategyRun identifies one strategy replayed in a run.
type StrategyRun struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Version    int    `json:"version"`
	ParamsHash string `json:"params_hash"`
	Params     any    `json:"params"`
}

// Summary is the list view of a run.
type Summary struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	CreatedAt  time.Time `json:"created_at"`
	From       string    `json:"from"`
	To         string    `json:"to"`
	Symbols    []string  `json:"symbols"`
	StrategyID string    `json:"strategy_id"`
	ParamsHash string    `json:"params_hash"`
	Profile    string    `json:"profile,omitempty"`
	Metrics    Metrics   `json:"metrics"`
}

// Summary returns the list view.
func (r Result) Summary() Summary {
	return Summary{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, From: r.Request.From, To: r.Request.To,
		Symbols: r.Request.Symbols, StrategyID: r.StrategyID, ParamsHash: r.ParamsHash, Profile: r.Request.Profile, Metrics: r.Metrics}
}

// Run executes a backtest. newScratch opens an empty book.
func Run(ctx context.Context, src Source, newScratch func(context.Context) (Scratch, error), cfg Config, req Request) (Result, error) {
	began := time.Now()
	if cfg.QuoteSpreadBps == 0 {
		cfg.QuoteSpreadBps = 10
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	if err := req.Validate(); err != nil {
		return Result{}, err
	}
	strats, err := selectStrategies(cfg, req.Strategies)
	if err != nil {
		return Result{}, err
	}
	cfg.Execution.NoCosts = cfg.NoCosts
	if cfg.NoCosts {
		cfg.Execution.SlippageBps, cfg.Execution.MinSlippageCents, cfg.Execution.CommissionCents, cfg.Execution.SellFeeBps = 0, 0, 0, 0
	}
	from, _ := time.ParseInLocation(time.DateOnly, req.From, market.Exchange)
	to, _ := time.ParseInLocation(time.DateOnly, req.To, market.Exchange)
	tfDur, err := cfg.Timeframe.Duration()
	if err != nil {
		return Result{}, err
	}
	if req.StartingCapitalCents != 0 && req.StartingCapitalCents != cfg.StartingCapital {
		if req.ScaleLimits && cfg.StartingCapital > 0 {
			cfg.Limits = ScaleLimits(cfg.Limits, float64(req.StartingCapitalCents)/float64(cfg.StartingCapital))
		}
		cfg.StartingCapital = req.StartingCapitalCents
	}

	cal, err := src.StoredCalendar(ctx, from.AddDate(0, 0, -40), to.AddDate(0, 0, 1))
	if err != nil {
		return Result{}, err
	}
	if !cal.Covers(req.From) || !cal.Covers(req.To) {
		return Result{}, fmt.Errorf("the stored market calendar does not cover %s..%s: download history first (make backtest ... FETCH=1, or \"Download missing history\" on the Backtesting page)", req.From, req.To)
	}
	var sessions []market.Session
	for _, s := range cal.Sessions() {
		if s.Date >= req.From && s.Date <= req.To {
			sessions = append(sessions, s)
		}
	}
	if len(sessions) == 0 {
		return Result{}, errors.New("no trading sessions in range")
	}

	if cfg.RunID == "" {
		cfg.RunID = NewRunID()
	}
	feed, loadBars, feedWarning, err := chooseFeed(ctx, src, cfg, req.Symbols, sessions[0].Open, sessions[len(sessions)-1].Close)
	if err != nil {
		return Result{}, err
	}
	res := Result{ID: cfg.RunID, Name: req.Name, CreatedAt: time.Now().UTC(), Request: req, Timeframe: cfg.Timeframe,
		Feed: feed, Limits: cfg.Limits, Warnings: []string{}}
	describeStrategies(&res, strats)
	res.Warnings = append(res.Warnings, cfg.Notes...)
	if feedWarning != "" {
		res.Warnings = append(res.Warnings, feedWarning)
	}
	res.Assumptions = map[string]any{
		"quote_model":      fmt.Sprintf("bid/ask around the last completed bar close: full spread at least %.0f bps and 1 cent, wider for stocks whose last %d sessions show it; decisions at bar close", cfg.QuoteSpreadBps, spreadSessions),
		"slippage_bps":     cfg.Execution.SlippageBps,
		"sell_fee_bps":     cfg.Execution.SellFeeBps,
		"commission_cents": cfg.Execution.CommissionCents,
		"partial_fills":    false,
		"ai":               aiAssumption(cfg.AIGate != nil),
		"starting_capital": cfg.StartingCapital,
		"eod_exit_minutes": cfg.EODExitMinutes,
		"stop_check":       "bid and completed bar lows since entry (exit no better than the stop)",
		"history_sessions": cfg.HistorySessions,
		"limits_scaled":    req.ScaleLimits && req.StartingCapitalCents != 0,
	}
	if cfg.NoCosts {
		res.Assumptions["no_costs"] = true
		res.Assumptions["quote_model"] = "no costs: every order fills at the last completed bar close; decisions at bar close"
		res.Warnings = append(res.Warnings, NoCostsWarning)
	}

	// Load bars once (history for warm-up plus the range).
	rp := &replay{cal: cal, bars: map[string][]market.Bar{}, tf: cfg.Timeframe, tfDur: tfDur, feed: feed,
		validation: src.ValidationConfig(), spreadBps: cfg.QuoteSpreadBps, noCosts: cfg.NoCosts}
	h := sha256.New()
	// NoCosts only shows when it is on, so other runs keep the fingerprint
	// they had before it existed.
	execution := strings.Replace(fmt.Sprintf("%+v", cfg.Execution), " NoCosts:false", "", 1)
	fmt.Fprintf(h, "v2|%s|%s|%s|%v|%s|%s|%+v|%s|%v|%d|%v|", feed, req.From, req.To, req.Symbols, cfg.Timeframe, res.ParamsHash, cfg.Limits, execution, cfg.QuoteSpreadBps, cfg.StartingCapital, cfg.AIGate != nil)
	histFrom, lastDate := sessions[0].Open.AddDate(0, 0, -30), sessions[len(sessions)-1].Date
	splitSyms, splitFrom, err := SplitScope(cfg, req.Symbols, sessions[0].Date)
	if err != nil {
		return Result{}, err
	}
	splits, splitWarning := loadSplits(ctx, cfg, splitSyms, splitFrom, lastDate)
	if splitWarning != "" {
		res.Warnings = append(res.Warnings, splitWarning)
	}
	var applied []market.Split
	for _, sym := range req.Symbols {
		bars, err := loadBars(ctx, sym, cfg.Timeframe, histFrom, sessions[len(sessions)-1].Close.Add(time.Hour))
		if err != nil {
			return Result{}, err
		}
		sort.Slice(bars, func(i, j int) bool { return bars[i].Start.Before(bars[j].Start) })
		applied = append(applied, splitAdjust(sym, bars, splits, lastDate)...)
		if d := suspectSplits(bars); len(d) > 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: the price roughly halved or doubled overnight on %s with no known split. Check it before trusting this result.", sym, strings.Join(d, ", ")))
		}
		rp.bars[sym] = bars
		inRange := 0
		for _, b := range bars {
			if !b.Start.Before(sessions[0].Open) {
				inRange++
			}
			fmt.Fprintf(h, "%s%d%.4f%.4f%.4f%.4f%d", sym, b.Start.Unix(), b.Open, b.High, b.Low, b.Close, b.Volume)
		}
		if inRange == 0 {
			res.Warnings = append(res.Warnings, fmt.Sprintf("%s: no price bars stored for this range; tick \"Download missing history\" (or FETCH=1)", sym))
		}
	}
	regimeFilter, regimeWarnings, err := setupRegime(ctx, src, rp, cfg, sessions, splits, h)
	if err != nil {
		return Result{}, err
	}
	res.Warnings = append(res.Warnings, regimeWarnings...)
	res.dataWarnings = slices.Clone(res.Warnings)
	res.Assumptions["market_regime"] = DescribeRegime(cfg.Regime)
	res.Assumptions["splits"] = describeSplits(applied)
	res.Assumptions["news"] = "not replayed: no earnings-day or headline filter in backtests"
	res.Fingerprint = hex.EncodeToString(h.Sum(nil))[:16]

	scratch, err := newScratch(ctx)
	if err != nil {
		return Result{}, err
	}
	defer scratch.Close()
	for _, st := range strats {
		if err := scratch.EnsureStrategy(ctx, st, strategy.ParamsToJSON(st.Params())); err != nil {
			return Result{}, err
		}
	}
	rp.now = sessions[0].Open
	days := int(math.Ceil(sessions[len(sessions)-1].Close.Sub(sessions[0].Open).Hours()/24)) + 1
	eng, err := simulation.NewEngine(scratch.Simulation(), rp, simulation.Config{
		Limits: cfg.Limits, Timeframe: cfg.Timeframe, StartingCapital: cfg.StartingCapital, DurationDays: days,
		EODExitMinutes: cfg.EODExitMinutes, EntryOrderTTL: tfDur, SnapshotEvery: 30 * time.Minute,
		Execution: cfg.Execution, FallbackSpreadBps: cfg.FallbackSpreadBps, Logger: cfg.Logger, EntryFilter: regimeFilter,
	})
	if err != nil {
		return Result{}, err
	}
	if _, err := eng.Start(ctx, "backtest "+res.ID); err != nil {
		return Result{}, err
	}

	m := &res.Metrics
	diag := diagnostics{}
	m.RejectionReasons, m.ExitReasons, m.BySymbol = map[string]int{}, map[string]int{}, map[string]money.Cents{}
	if cfg.AIGate != nil {
		m.AIGate = &AIGateStats{}
	}
	sc := scanner.New(rp, scratch, func() []strategy.Strategy { return strats }, scanner.Config{
		Timeframe: cfg.Timeframe, HistorySessions: cfg.HistorySessions,
		OnNewSignal: func(ctx context.Context, sig strategy.Signal, _ strategy.Evaluation, _ []market.Bar, _ market.Session) {
			if sig.Action == strategy.ActionEnterLong {
				m.Signals++
			}
			allowed, why := true, "backtest: AI not replayed"
			if cfg.AIGate != nil && sig.Action == strategy.ActionEnterLong {
				ok, reason, found := cfg.AIGate(sig.UID)
				switch {
				case !found:
					m.AIGate.Missing++
					why = "backtest: no stored AI review"
				case !ok:
					m.AIGate.Reviewed++
					m.AIGate.Vetoed++
					allowed, why = false, "stored AI review: "+reason
				default:
					m.AIGate.Reviewed++
					why = "stored AI review: " + reason
				}
			}
			out := eng.HandleSignal(ctx, sig, allowed, why)
			if out.Status == "rejected_risk" || out.Status == "order_rejected" {
				m.EntriesRejected++
				reason := strings.SplitN(out.Reason, ":", 2)[0]
				m.RejectionReasons[reason]++
				diag.get(sig.Symbol).RiskBlocked[reason]++
			}
		},
	})

	spreadSum := map[string]float64{}
	for _, s := range sessions {
		if err := ctx.Err(); err != nil {
			return Result{}, err
		}
		m.Sessions++
		rp.now = s.Open
		for _, sym := range req.Symbols {
			spreadSum[sym] += rp.spreadFor(sym)
		}
		for t := s.Open.Add(tfDur); !t.After(s.Close); t = t.Add(tfDur) {
			rp.now = t.Add(time.Second)
			diag.record(sc.Run(ctx, req.Symbols))
			if err := eng.Tick(ctx); err != nil {
				return Result{}, fmt.Errorf("tick %s: %w", rp.now, err)
			}
		}
		if cfg.Progress != nil {
			cfg.Progress(m.Sessions, len(sessions))
		}
		v, err := eng.Status(ctx)
		if err == nil && v.Day != nil && v.Day.Halted {
			m.HaltedDays++
		}
		if err == nil && v.Valuation != nil {
			res.Equity = append(res.Equity, EquityPoint{Time: s.Close, Equity: v.Valuation.Equity})
		}
	}

	spreads := make([]string, len(req.Symbols))
	for i, sym := range req.Symbols {
		spreads[i] = fmt.Sprintf("%s %.0f", sym, spreadSum[sym]/float64(len(sessions)))
	}
	if !cfg.NoCosts {
		res.Assumptions["spread_bps_average"] = strings.Join(spreads, ", ")
	}

	acct := eng.AccountID(ctx)
	store := scratch.Simulation()
	if res.Trades, err = store.Trades(ctx, acct, 100000); err != nil {
		return Result{}, err
	}
	sort.Slice(res.Trades, func(i, j int) bool { return res.Trades[i].ClosedAt.Before(res.Trades[j].ClosedAt) })
	snaps, err := store.Snapshots(ctx, acct, time.Time{}, 100000)
	if err != nil {
		return Result{}, err
	}
	if len(snaps) > 0 {
		res.Equity = res.Equity[:0]
		for _, s := range snaps {
			res.Equity = append(res.Equity, EquityPoint{Time: s.TakenAt, Equity: s.Equity})
		}
	}
	v, err := eng.Status(ctx)
	if err != nil {
		return Result{}, err
	}
	final := cfg.StartingCapital
	if v.Valuation != nil {
		final = v.Valuation.Equity
	} else if v.Account != nil {
		final = v.Account.Cash
	}
	computeMetrics(m, cfg.StartingCapital, final, res.Trades, res.Equity)
	m.ByStrategy = performance.ByStrategy(res.Trades)
	if v.Account != nil {
		m.Fees = v.Account.Fees
	}
	res.Diagnostics = diag.out()
	for _, sym := range req.Symbols {
		sd := res.Diagnostics[sym]
		if sd.Skipped == nil {
			sd = *diag.get(sym)
		}
		for _, b := range rp.bars[sym] {
			if !b.Start.Before(sessions[0].Open) {
				sd.BarsInRange++
			}
		}
		res.Diagnostics[sym] = sd
	}
	res.BuyHold, res.Benchmark = buyAndHold(rp.bars, req.Symbols, sessions, cfg.StartingCapital)
	if n := len(res.Benchmark); n > 0 {
		m.BuyHoldPnL = res.Benchmark[n-1].Equity - cfg.StartingCapital
		m.BuyHoldReturnPct = round2(float64(m.BuyHoldPnL) / float64(cfg.StartingCapital) * 100)
	}
	if m.Trades == 0 {
		if m.Signals == 0 {
			res.Warnings = append(res.Warnings, "No trades: the strategy found no qualifying entries in this range, so the account stayed in cash.")
		} else {
			res.Warnings = append(res.Warnings, fmt.Sprintf("No trades: the strategy produced %d entry signals, but the risk rules blocked every one (%s), so the account stayed in cash.",
				m.Signals, topKeys(m.RejectionReasons, 3)))
			if m.RejectionReasons["position_size"] > 0 {
				res.Warnings = append(res.Warnings, fmt.Sprintf("position_size: one share costs more than the %s position cap (whole shares only). Raise the starting capital with \"Scale risk limits with capital\" on, or choose cheaper stocks.",
					cfg.Limits.MaxPositionValue))
			}
		}
		res.Warnings = append(res.Warnings, explainNoTrades(res.Diagnostics, req.Symbols)...)
	}
	res.DurationMs = time.Since(began).Milliseconds()
	return res, nil
}

func aiAssumption(gated bool) string {
	if gated {
		return "stored local-AI reviews replayed as a gate (no model is called); signals without a stored review are decided by strategy and risk rules"
	}
	return "not replayed: entries decided by strategy and risk rules only"
}

// DescribeRegime is a run's "market_regime" assumption under c.
func DescribeRegime(c *regime.Config) string {
	if c == nil || !c.Enabled {
		return "off"
	}
	return fmt.Sprintf("on: %s %d/%d-day EMA, risk-off drawdown %.2f%%, risk-off %s",
		strings.Join(c.Symbols, "+"), c.FastEMA, c.SlowEMA, c.RiskOffDrawdownPct, c.RiskOffAction)
}

// Identity returns the StrategyID and ParamsHash a run with cfg's enabled
// strategies would have.
func Identity(cfg Config) (id, hash string, err error) {
	strats, err := selectStrategies(cfg, nil)
	if err != nil {
		return "", "", err
	}
	var r Result
	describeStrategies(&r, strats)
	return r.StrategyID, r.ParamsHash, nil
}

// describeStrategies records which strategies ran. A single strategy keeps
// the original shape (StrategyID/ParamsHash/Params of that strategy).
func describeStrategies(res *Result, strats []strategy.Strategy) {
	ids, hashes := make([]string, 0, len(strats)), make([]string, 0, len(strats))
	params := map[string]any{}
	for _, st := range strats {
		res.Strategies = append(res.Strategies, StrategyRun{ID: st.ID(), Name: st.Name(), Version: st.Version(),
			ParamsHash: st.ParamsHash(), Params: st.Params()})
		ids, hashes = append(ids, st.ID()), append(hashes, st.ParamsHash())
		params[st.ID()] = st.Params()
	}
	res.StrategyID, res.StrategyVer, res.ParamsHash = strings.Join(ids, "+"), strats[0].Version(), strings.Join(hashes, "+")
	res.Params = params
	if len(strats) == 1 {
		res.Params = strats[0].Params()
	}
}

// ScaleLimits multiplies the dollar limits by f (counts and prices are kept).
func ScaleLimits(l risk.Limits, f float64) risk.Limits {
	sc := func(c money.Cents) money.Cents { return money.Cents(math.Round(float64(c) * f)) }
	l.MaxExposure, l.MaxPositionValue = sc(l.MaxExposure), sc(l.MaxPositionValue)
	l.RiskPerTradeMin, l.RiskPerTradeMax, l.DailyLossLimit = sc(l.RiskPerTradeMin), sc(l.RiskPerTradeMax), sc(l.DailyLossLimit)
	return l
}

func computeMetrics(m *Metrics, start, final money.Cents, trades []broker.Trade, eq []EquityPoint) {
	m.StartingCapital, m.FinalEquity, m.NetPnL = start, final, final-start
	m.ReturnPct = round2(float64(final-start) / float64(start) * 100)
	var grossWin, grossLoss money.Cents
	for _, t := range trades {
		m.Trades++
		m.ExitReasons[t.ExitReason]++
		m.BySymbol[t.Symbol] += t.NetPnL
		if t.NetPnL > 0 {
			m.Wins++
			grossWin += t.NetPnL
		} else {
			m.Losses++
			grossLoss -= t.NetPnL
		}
	}
	if m.Trades > 0 {
		m.WinRate = round2(float64(m.Wins) / float64(m.Trades))
		m.Expectancy = (grossWin - grossLoss) / money.Cents(m.Trades)
	}
	if m.Wins > 0 {
		m.AvgWin = grossWin / money.Cents(m.Wins)
	}
	if m.Losses > 0 {
		m.AvgLoss = -grossLoss / money.Cents(m.Losses)
	}
	if grossLoss > 0 {
		m.ProfitFactor = round2(float64(grossWin) / float64(grossLoss))
	}
	peak := start
	for _, p := range eq {
		peak = money.Max(peak, p.Equity)
		if dd := peak - p.Equity; dd > m.MaxDrawdown {
			m.MaxDrawdown = dd
			m.MaxDrawdownPct = round2(float64(dd) / float64(peak) * 100)
		}
	}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// NewRunID returns a new random-looking run ID.
func NewRunID() string {
	h := sha256.Sum256([]byte(time.Now().String() + strconv.FormatUint(rand.Uint64(), 10)))
	return "bt_" + hex.EncodeToString(h[:6])
}

type barLoader func(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)

// chooseFeed picks the feed to replay: the history feed (normally SIP) when
// every symbol has bars stored for it in [from, to], otherwise the source's
// live feed, with a warning that says why.
func chooseFeed(ctx context.Context, src Source, cfg Config, symbols []string, from, to time.Time) (market.Feed, barLoader, string, error) {
	live := src.Feed()
	fs, ok := src.(FeedSource)
	if cfg.HistoryFeed == "" || cfg.HistoryFeed == live || !ok {
		return live, src.StoredBars, "", nil
	}
	hist := cfg.HistoryFeed
	var missing []string
	for _, sym := range symbols {
		bars, err := fs.StoredBarsFeed(ctx, hist, sym, cfg.Timeframe, from, to)
		if err != nil {
			return "", nil, "", err
		}
		if len(bars) == 0 {
			missing = append(missing, sym)
		}
	}
	if len(missing) == 0 {
		return hist, func(ctx context.Context, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
			return fs.StoredBarsFeed(ctx, hist, sym, tf, from, to)
		}, "", nil
	}
	return live, src.StoredBars, fmt.Sprintf("Used %s bars because no %s history is stored for %s in this range. Tick \"Download missing history\" (or FETCH=1) to fetch %s.",
		strings.ToUpper(string(live)), strings.ToUpper(string(hist)), strings.Join(missing, ", "), strings.ToUpper(string(hist))), nil
}

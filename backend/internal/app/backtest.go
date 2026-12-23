package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/backtest"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// backtestStore adapts storage.BacktestStore to backtest.Store.
type backtestStore struct{ s *storage.BacktestStore }

func (b backtestStore) SaveResult(ctx context.Context, r backtest.Result) error {
	sum, err := json.Marshal(r.Summary())
	if err != nil {
		return err
	}
	full, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return b.s.Save(ctx, storage.BacktestRecord{ID: r.ID, Name: r.Name, CreatedAt: r.CreatedAt, From: r.Request.From,
		To: r.Request.To, Symbols: r.Request.Symbols, StrategyID: r.StrategyID, ParamsHash: r.ParamsHash,
		Fingerprint: r.Fingerprint, NetPnLCents: int64(r.Metrics.NetPnL), Trades: r.Metrics.Trades, Summary: sum, Result: full})
}

func (b backtestStore) List(ctx context.Context, limit int) ([]json.RawMessage, error) {
	return b.s.List(ctx, limit)
}

func (b backtestStore) Get(ctx context.Context, id string) (json.RawMessage, error) {
	r, err := b.s.Get(ctx, id)
	if errors.Is(err, storage.ErrBacktestNotFound) {
		return nil, backtest.ErrNotFound
	}
	return r, err
}

// backtestConfig is the run configuration: the current strategy parameters
// and the same risk limits and execution assumptions as the simulation.
func (a *App) backtestConfig() backtest.Config {
	c := a.cfg
	cfg := backtest.Config{
		Strategies: a.strats.All(), Default: enabledIDs(a.strats.Enabled()), Timeframe: market.Timeframe(c.MarketTimeframe), Limits: a.engine.Limits(),
		Execution: sim.Config{SlippageBps: a.effectiveSlippageBps(), CommissionCents: money.Nearest(c.SimCommission),
			SellFeeBps: c.SimSellFeeBps, Fractional: c.SimFractionalShares},
		StartingCapital: money.FromDollars(int64(c.SimulationStartingCapital)), EODExitMinutes: c.SimEODExitMinutes,
		FallbackSpreadBps: c.SimFallbackSpreadBps, Logger: a.log.With("component", "backtest"),
		Regime:      a.regimeForBacktest(),
		HistoryFeed: a.market.HistoryFeed(),
	}
	if a.cfg.AlpacaConfigured() {
		cfg.Splits = a.backtestSplits
	}
	if note, ok := a.historyRefused.Load().(string); ok && note != "" {
		// The subscription refused the history feed: replay what was stored
		// (the live feed) and say why, instead of suggesting a download.
		cfg.HistoryFeed = ""
		cfg.Notes = append(cfg.Notes, note)
	}
	return cfg
}

// splitCacheFor is how long a split list is used before asking again.
const splitCacheFor = 6 * time.Hour

// splitCache keeps recent split lists. A list answers every request inside
// its symbols and dates, so one lookup serves a whole comparison or
// autopilot cycle.
type splitCache struct {
	mu   sync.Mutex
	list []splitEntry // newest last
}

type splitEntry struct {
	at       time.Time
	symbols  map[string]bool
	from, to string
	splits   []market.Split
}

func (e splitEntry) covers(symbols []string, from, to string) bool {
	if from < e.from || to > e.to {
		return false
	}
	for _, s := range symbols {
		if !e.symbols[s] {
			return false
		}
	}
	return true
}

// find returns the newest covering entry.
func (c *splitCache) find(symbols []string, from, to string) (splitEntry, bool) {
	for _, e := range slices.Backward(c.list) {
		if e.covers(symbols, from, to) {
			return e, true
		}
	}
	return splitEntry{}, false
}

// backtestSplits lists the splits in a replayed range (a read-only Alpaca
// call, cached). When Alpaca fails, an older list still serves: past splits
// do not change.
func (a *App) backtestSplits(ctx context.Context, symbols []string, from, to string) ([]market.Split, error) {
	sp, ok := a.market.Splits()
	if !ok {
		return nil, errors.New("the market data provider has no split list")
	}
	c := &a.btSplits
	c.mu.Lock()
	defer c.mu.Unlock()
	old, known := c.find(symbols, from, to)
	if known && time.Since(old.at) < splitCacheFor {
		return old.splits, nil
	}
	f, err := time.Parse(time.DateOnly, from)
	if err != nil {
		return nil, err
	}
	t, err := time.Parse(time.DateOnly, to)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	list, err := sp.Splits(ctx, symbols, f, t)
	if err != nil {
		if known {
			return old.splits, nil
		}
		return nil, err
	}
	e := splitEntry{at: time.Now(), symbols: map[string]bool{}, from: from, to: to, splits: list}
	for _, s := range symbols {
		e.symbols[s] = true
	}
	if c.list = append(c.list, e); len(c.list) > 50 {
		c.list = slices.Delete(c.list, 0, 1)
	}
	return list, nil
}

// prepareAutopilot looks up the splits for a whole autopilot cycle, so every
// candidate is replayed on the same prices. Without them the cycle must not
// run: a split would look like a crash.
func (a *App) prepareAutopilot(ctx context.Context, symbols []string, from, to string) error {
	cfg := a.backtestConfig()
	if cfg.Splits == nil {
		return nil
	}
	syms, start, err := backtest.SplitScope(cfg, symbols, from)
	if err != nil {
		return err
	}
	_, err = cfg.Splits(ctx, syms, start, to)
	return err
}

func enabledIDs(sts []strategy.Strategy) []string {
	ids := make([]string, 0, len(sts))
	for _, s := range sts {
		ids = append(ids, s.ID())
	}
	return ids
}

// prepareBacktest downloads the calendar and bars a run needs (read-only
// market data calls).
func (a *App) prepareBacktest(ctx context.Context, req backtest.Request) error {
	from, err := time.ParseInLocation(time.DateOnly, req.From, market.Exchange)
	if err != nil {
		return err
	}
	to, err := time.ParseInLocation(time.DateOnly, req.To, market.Exchange)
	if err != nil {
		return err
	}
	if _, err := a.market.SyncCalendar(ctx, from.AddDate(0, 0, -45), to.AddDate(0, 0, 2)); err != nil {
		return fmt.Errorf("sync calendar: %w", err)
	}
	rep := a.market.BackfillHistory(ctx, req.Symbols, market.Timeframe(a.cfg.MarketTimeframe), from.AddDate(0, 0, -35), to.AddDate(0, 0, 1))
	a.historyRefused.Store(rep.Note)
	for _, r := range rep.Results {
		if r.Error != "" {
			return fmt.Errorf("fetch %s %s bars: %s", r.Symbol, rep.Feed, r.Error)
		}
	}
	a.log.Info("backtest history downloaded", "feed", rep.Feed, "symbols", req.Symbols, "note", rep.Note)
	return a.prepareRegimeBacktest(ctx, from, to)
}

func (a *App) buildBacktest() {
	a.btCtx, a.btCancel = context.WithCancel(context.Background())
	mc := backtest.ManagerConfig{
		Source: a.market, Store: backtestStore{a.db.Backtests()}, Config: a.backtestConfig, Logger: a.log.With("component", "backtest"),
		NewScratch: func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		Variant:    a.backtestVariant, StoredAI: a.storedAIVerdicts, Comparisons: backtestStore{a.db.Backtests()},
	}
	if a.cfg.AlpacaConfigured() {
		mc.Prepare = a.prepareBacktest
	}
	a.backtests = backtest.NewManager(a.btCtx, mc)
}

// Backtest runs one backtest synchronously (for the CLI) and stores it.
func (a *App) Backtest(ctx context.Context, req backtest.Request, fetch bool) (backtest.Result, error) {
	if err := req.Validate(); err != nil {
		return backtest.Result{}, err
	}
	if fetch {
		if !a.cfg.AlpacaConfigured() {
			return backtest.Result{}, errors.New("FETCH=1 needs Alpaca keys in .env")
		}
		if err := a.prepareBacktest(ctx, req); err != nil {
			return backtest.Result{}, err
		}
	}
	cfg, _, err := a.backtestVariant(a.backtestConfig(), req.Profile)
	if err != nil {
		return backtest.Result{}, err
	}
	res, err := backtest.Run(ctx, a.market, func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		cfg, req)
	if err != nil {
		return res, err
	}
	return res, backtestStore{a.db.Backtests()}.SaveResult(ctx, res)
}

// BacktestNoCosts replays req twice on the same stored prices and settings,
// with trading costs and without (D-079). Neither run is saved, so a result
// without costs can never be mistaken for how the strategy trades.
func (a *App) BacktestNoCosts(ctx context.Context, req backtest.Request, fetch bool) (with, without backtest.Result, err error) {
	if err := req.Validate(); err != nil {
		return with, without, err
	}
	if fetch {
		if !a.cfg.AlpacaConfigured() {
			return with, without, errors.New("FETCH=1 needs Alpaca keys in .env")
		}
		if err := a.prepareBacktest(ctx, req); err != nil {
			return with, without, err
		}
	}
	cfg, _, err := a.backtestVariant(a.backtestConfig(), req.Profile)
	if err != nil {
		return with, without, err
	}
	scratch := func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) }
	if with, err = backtest.Run(ctx, a.market, scratch, cfg, req); err != nil {
		return with, without, err
	}
	cfg.NoCosts = true
	without, err = backtest.Run(ctx, a.market, scratch, cfg, req)
	return with, without, err
}

// Close releases the database (for tools that never call Run).
func (a *App) Close() error {
	a.btCancel()
	a.backtests.Wait()
	if a.lab != nil {
		a.lab.Wait()
	}
	return a.db.Close()
}

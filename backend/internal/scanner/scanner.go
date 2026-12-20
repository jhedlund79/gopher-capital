// Package scanner runs the active strategy over the symbol universe using
// stored market data and records the resulting signals.
package scanner

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Market is the stored-market-data view the scanner needs.
type Market interface {
	CachedCalendar(ctx context.Context) (*market.Calendar, error)
	StoredBars(ctx context.Context, symbol string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error)
	Feed() market.Feed
	Now() time.Time
	ValidationConfig() market.ValidationConfig
}

// SignalStore persists signals.
type SignalStore interface {
	SaveSignal(ctx context.Context, s strategy.Signal) (bool, error)
}

// SymbolScan is the outcome for one symbol.
type SymbolScan struct {
	Symbol      string               `json:"symbol"`
	Evaluation  *strategy.Evaluation `json:"evaluation,omitempty"`
	DataQuality *market.SeriesReport `json:"data_quality,omitempty"`
	Signal      *strategy.Signal     `json:"signal,omitempty"`
	NewSignal   bool                 `json:"new_signal"`
	Skipped     string               `json:"skipped,omitempty"`
}

// Result is one scan over the universe.
type Result struct {
	RanAt       time.Time        `json:"ran_at"`
	Live        bool             `json:"live"` // market open: signals are recorded
	SessionDate string           `json:"session_date"`
	StrategyID  string           `json:"strategy_id"`
	ParamsHash  string           `json:"params_hash"`
	Timeframe   market.Timeframe `json:"timeframe"`
	Symbols     []SymbolScan     `json:"symbols"`
	Error       string           `json:"error,omitempty"`
}

// Config configures a Scanner.
type Config struct {
	Timeframe market.Timeframe
	// HistorySessions is how many prior sessions of bars to load (for
	// relative volume and indicator warm-up). Default 12.
	HistorySessions int
	Logger          *slog.Logger
	// OnNewSignal, if set, runs for each newly recorded signal (e.g. AI review).
	OnNewSignal func(ctx context.Context, sig strategy.Signal, ev strategy.Evaluation, today []market.Bar, sess market.Session)
}

// Scanner evaluates the strategy across symbols.
type Scanner struct {
	m        Market
	store    SignalStore
	strategy func() strategy.Strategy // current strategy (params may change at runtime)
	cfg      Config

	mu   sync.Mutex
	last *Result
}

// New builds a Scanner.
func New(m Market, store SignalStore, current func() strategy.Strategy, cfg Config) *Scanner {
	if cfg.HistorySessions == 0 {
		cfg.HistorySessions = 12
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.New(slog.DiscardHandler)
	}
	return &Scanner{m: m, store: store, strategy: current, cfg: cfg}
}

// Last returns the most recent scan.
func (s *Scanner) Last() *Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.last
}

// Run scans the symbols. Signals are recorded only while the market is open;
// otherwise the scan is informational (evaluating the latest session).
func (s *Scanner) Run(ctx context.Context, symbols []string) Result {
	st := s.strategy()
	now := s.m.Now()
	res := Result{RanAt: now.UTC(), StrategyID: st.ID(), ParamsHash: st.ParamsHash(), Timeframe: s.cfg.Timeframe, Symbols: []SymbolScan{}}
	defer func() {
		s.mu.Lock()
		r := res
		s.last = &r
		s.mu.Unlock()
	}()

	cal, err := s.m.CachedCalendar(ctx)
	if err != nil {
		res.Error = err.Error()
		return res
	}
	sess, live := cal.SessionAt(now)
	if !live {
		var ok bool
		if sess, ok = cal.Previous(now); !ok {
			res.Error = "no trading session in the stored calendar (run a market sync)"
			return res
		}
	}
	res.Live, res.SessionDate = live, sess.Date
	from := historyStart(cal, sess, s.cfg.HistorySessions)

	for _, sym := range symbols {
		res.Symbols = append(res.Symbols, s.scanOne(ctx, st, sym, sess, from, now, live))
	}
	return res
}

func historyStart(cal *market.Calendar, sess market.Session, n int) time.Time {
	prior := []market.Session{}
	for _, x := range cal.Sessions() {
		if x.Open.Before(sess.Open) {
			prior = append(prior, x)
		}
	}
	if len(prior) >= n {
		return prior[len(prior)-n].Open
	}
	if len(prior) > 0 {
		return prior[0].Open
	}
	return sess.Open.AddDate(0, 0, -2*n)
}

func (s *Scanner) scanOne(ctx context.Context, st strategy.Strategy, sym string, sess market.Session, from, now time.Time, live bool) SymbolScan {
	out := SymbolScan{Symbol: sym}
	bars, err := s.m.StoredBars(ctx, sym, s.cfg.Timeframe, from, sess.Close)
	if err != nil {
		out.Skipped = "load bars: " + err.Error()
		return out
	}
	complete := bars[:0:0]
	var today []market.Bar
	for _, b := range bars {
		if !market.IsComplete(b, now) {
			continue
		}
		complete = append(complete, b)
		if !b.Start.Before(sess.Open) {
			today = append(today, b)
		}
	}
	rep, err := market.ValidateSeries(sym, s.cfg.Timeframe, sess, today, now, s.m.ValidationConfig())
	if err != nil {
		out.Skipped = err.Error()
		return out
	}
	out.DataQuality = &rep
	if !rep.Usable {
		out.Skipped = "data quality: " + firstProblem(rep)
		return out
	}
	ev := st.Evaluate(strategy.Input{Symbol: sym, Bars: complete, Session: sess, Now: now})
	out.Evaluation = &ev
	if !live || ev.Action == strategy.ActionNone {
		return out
	}
	sig, err := strategy.NewSignal(st, ev, s.cfg.Timeframe, s.m.Feed(), now)
	if err != nil {
		out.Skipped = err.Error()
		return out
	}
	inserted, err := s.store.SaveSignal(ctx, sig)
	if err != nil {
		out.Skipped = err.Error()
		return out
	}
	out.Signal, out.NewSignal = &sig, inserted
	if inserted {
		s.cfg.Logger.Info("signal", "symbol", sym, "action", sig.Action, "price", sig.Price, "score", sig.Score)
		if s.cfg.OnNewSignal != nil {
			s.cfg.OnNewSignal(ctx, sig, ev, today, sess)
		}
	}
	return out
}

func firstProblem(r market.SeriesReport) string {
	if r.Stale {
		return "stale data"
	}
	for _, i := range r.Issues {
		if i.Severity == market.SeverityError {
			return i.Message
		}
	}
	if r.Present == 0 {
		return "no bars for the session yet"
	}
	return fmt.Sprintf("coverage %.0f%%", 100*r.Coverage)
}

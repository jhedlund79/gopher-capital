package app

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/ai"
	"github.com/jhedlund79/microtrader-ai/backend/internal/autopilot"
	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/candidates"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
	"github.com/jhedlund79/microtrader-ai/backend/internal/tuner"
)

// Autopilot wiring: the tuner's sources, the parameter evaluator, stored
// history, simulated results for rollback, audit and alerts. Other
// candidate sources and evaluators (the AI strategy lab) are passed to
// buildAutopilot from New.

// buildAutopilot creates the autopilot. extraSources and extraEvaluators
// let other packages (the strategy lab) plug in.
func (a *App) buildAutopilot(ctx context.Context, extraSources []candidates.Source, extraEvaluators []autopilot.Evaluator) error {
	rp := autopilot.Replayer{
		Source:     a.market,
		NewScratch: func(ctx context.Context) (backtest.Scratch, error) { return storage.OpenScratch(ctx) },
		Config:     a.backtestConfig,
	}
	var chat *ai.Ollama
	if o, err := ai.NewOllama(a.cfg.OllamaBaseURL, 2*time.Duration(max(a.cfg.AITimeout, 30))*time.Second); err == nil {
		chat = o
	}
	model := func() string {
		if chat == nil || a.analyzer.Mode() == ai.ModeOff {
			return ""
		}
		return a.analyzer.Model()
	}
	var ap *autopilot.Autopilot
	step := func() float64 {
		if ap == nil {
			return tuner.DefaultStep
		}
		return ap.Settings().Step()
	}
	sources := []candidates.Source{&tuner.Search{Step: step}}
	var explainer autopilot.Explainer
	if chat != nil {
		sources = append(sources, &tuner.AISource{Chat: chat, Model: model, Step: step, NumCtx: a.cfg.OllamaNumCtx})
		explainer = &autopilot.AIExplainer{Chat: chat, Model: model, NumCtx: a.cfg.OllamaNumCtx}
	}
	sources = append(sources, extraSources...)
	evaluators := append([]autopilot.Evaluator{&autopilot.ParamsEvaluator{Replayer: rp, Strategies: a.strats}}, extraEvaluators...)
	if a.lab != nil {
		evaluators = append(evaluators, &rulesEvaluator{app: a, rp: rp})
	}
	var err error
	ap, err = autopilot.New(ctx, autopilot.Config{
		Store: autopilot.NewSQLStore(a.db.DB), Sources: sources, Evaluators: evaluators, Baseline: rp.Baseline, Prepare: a.prepareAutopilot,
		History: autopilotHistory{a}, Live: autopilotLive{a}, Explainer: explainer,
		Calendar: a.market.CachedCalendar,
		Notify: func(ctx context.Context, title, body string) {
			a.alerts.Send(ctx, "autopilot", title, body)
		},
		Audit: func(ctx context.Context, action string, details map[string]any) {
			b, _ := json.Marshal(details)
			if err := a.db.RecordAudit(ctx, storage.AuditEvent{Category: "autopilot", Action: action, Actor: "autopilot",
				Subject: fmt.Sprint(details["change_id"]), Details: string(b)}); err != nil {
				a.log.Error("audit write failed", "err", err)
			}
		},
		Logger: a.log.With("component", "autopilot"),
		// Real money: every promotion needs Jason's approval (D-047). Live
		// trading does not exist yet, so this is false today.
		RealMoney: a.autopilotRealMoney,
	})
	if err != nil {
		return err
	}
	a.autopilot = ap
	return nil
}

// autopilotHistory implements autopilot.HistorySource.
type autopilotHistory struct{ a *App }

// Coverage picks the symbols to evaluate on (the watched universe that has
// stored bars, else the symbols with the most stored bars; at most the
// backtest's symbol limit) and the stored trading sessions they cover.
func (h autopilotHistory) Coverage(ctx context.Context) ([]string, []string, error) {
	a := h.a
	feeds := []string{string(a.market.Feed())}
	if hf := a.market.HistoryFeed(); hf != "" && hf != a.market.Feed() {
		feeds = append(feeds, string(hf))
	}
	cov, err := a.db.BarCoverage(ctx, a.cfg.MarketTimeframe, feeds)
	if err != nil {
		return nil, nil, err
	}
	byS := map[string]storage.BarCoverage{}
	for _, c := range cov {
		byS[c.Symbol] = c
	}
	var picked []storage.BarCoverage
	for _, s := range a.symbols() {
		if c, ok := byS[s]; ok && c.Bars > 0 {
			picked = append(picked, c)
		}
	}
	if len(picked) == 0 {
		picked = slices.Clone(cov)
		slices.SortFunc(picked, func(x, y storage.BarCoverage) int { return cmp.Compare(y.Bars, x.Bars) })
	}
	if len(picked) > backtest.MaxSymbols {
		picked = picked[:backtest.MaxSymbols]
	}
	if len(picked) == 0 {
		return nil, nil, nil
	}
	first, last := picked[0].First, picked[0].Last
	syms := make([]string, 0, len(picked))
	for _, c := range picked {
		syms = append(syms, c.Symbol)
		first, last = minTime(first, c.First), maxTime(last, c.Last)
	}
	slices.Sort(syms)
	cal, err := a.market.StoredCalendar(ctx, first.AddDate(0, 0, -1), last.AddDate(0, 0, 1))
	if err != nil {
		return nil, nil, err
	}
	fromD, toD := market.ExchangeDate(first), market.ExchangeDate(last)
	var sessions []string
	for _, s := range cal.Sessions() {
		if s.Date >= fromD && s.Date <= toD && cal.Covers(s.Date) {
			sessions = append(sessions, s.Date)
		}
	}
	return syms, sessions, nil
}

func minTime(a, b time.Time) time.Time {
	if b.Before(a) {
		return b
	}
	return a
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

// Snapshot gives sources the enabled strategies' parameters and a short
// summary of simulated results. No credentials or account identifiers.
func (h autopilotHistory) Snapshot(ctx context.Context) candidates.History {
	a := h.a
	out := candidates.History{Strategies: map[string]map[string]any{}}
	for _, st := range a.strats.Enabled() {
		out.Strategies[st.ID()] = tuner.FieldMap(st.Params())
	}
	if acct := a.engine.AccountID(ctx); acct != "" {
		if trades, err := a.db.Insights().AllTrades(ctx, acct); err == nil && len(trades) > 0 {
			var net money.Cents
			wins := 0
			for _, t := range trades {
				net += t.NetPnL
				if t.NetPnL > 0 {
					wins++
				}
			}
			out.Summary = fmt.Sprintf("Simulation so far: %d closed trades, %d winners, net P&L %s.", len(trades), wins, net)
		}
	}
	return out
}

// autopilotLive implements autopilot.LiveMonitor from the simulated book.
type autopilotLive struct{ a *App }

func (l autopilotLive) Since(ctx context.Context, strategyID string, since time.Time) (autopilot.Live, error) {
	a := l.a
	var out autopilot.Live
	acct := a.engine.AccountID(ctx)
	if acct == "" {
		return out, nil
	}
	trades, err := a.db.Insights().AllTrades(ctx, acct)
	if err != nil {
		return out, err
	}
	slices.SortFunc(trades, func(x, y broker.Trade) int { return x.ClosedAt.Compare(y.ClosedAt) })
	var cum, peak money.Cents
	for _, t := range trades {
		if t.Strategy != strategyID || t.OpenedAt.Before(since) {
			continue
		}
		out.Trades++
		cum += t.NetPnL
		peak = max(peak, cum)
		out.MaxDrawdown = max(out.MaxDrawdown, peak-cum)
	}
	out.NetPnL = cum
	dates, err := a.db.SimulatedDates(ctx, acct)
	if err != nil {
		return out, err
	}
	now := time.Now()
	sinceD, today := market.ExchangeDate(since), market.ExchangeDate(now)
	afterClose := now.In(market.Exchange).Hour() >= 16
	for _, d := range dates {
		if d > sinceD && (d < today || (d == today && afterClose)) {
			out.Sessions++
		}
	}
	return out, nil
}

// autopilotRealMoney: with the live broker every autopilot change waits
// for Jason's approval (D-047, D-057).
func (a *App) autopilotRealMoney() bool { return a.cfg.LiveTradingEnabled || a.cfg.LiveBrokerActive() }

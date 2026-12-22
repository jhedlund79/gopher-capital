package reports

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/ai"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/performance"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

// Final is the end-of-session report (PROJECT.md §13).
type Final struct {
	Session     simulation.Session `json:"session"`
	GeneratedAt time.Time          `json:"generated_at"`
	Complete    bool               `json:"complete"` // false while the session is still running (interim report)
	Stats       performance.Stats  `json:"stats"`

	Strategy      StrategySection `json:"strategy"`
	AI            AISection       `json:"ai"`
	Risk          RiskSection     `json:"risk"`
	Data          DataSection     `json:"data_quality"`
	Baseline      *BaselineResult `json:"baseline,omitempty"`
	BaselineError string          `json:"baseline_error,omitempty"`

	Disclaimers []string `json:"disclaimers"`
}

// StrategySection summarises the strategy's signals.
type StrategySection struct {
	Strategies    []string       `json:"strategies"` // id@version/params hash seen during the session
	EntrySignals  int            `json:"entry_signals"`
	ExitSignals   int            `json:"exit_signals"`
	Executed      int            `json:"executed"`
	SignalOutcome map[string]int `json:"signal_outcomes"` // status → count
	// ByStrategy is each strategy's signals and closed-trade P&L.
	ByStrategy []StrategyResult `json:"by_strategy"`
}

// AISection summarises the local model's work.
type AISection struct {
	Models        []ai.ModelStats `json:"models"`
	Analyses      int             `json:"analyses"`
	Invalid       int             `json:"invalid"`
	Vetoes        int             `json:"vetoes"`
	Approved      int             `json:"approved"`
	ApprovedPnL   money.Cents     `json:"approved_trades_pnl_cents"`
	ApprovedWins  int             `json:"approved_trades_wins"`
	ApprovedCount int             `json:"approved_trades"`
}

// RiskSection lists rejected trades and shutdowns.
type RiskSection struct {
	Rejections       int                    `json:"rejections"`
	RejectionsByRule map[string]int         `json:"rejections_by_rule"`
	Halts            []simulation.RiskEvent `json:"halts"` // daily loss halts, emergency stops, reconcile mismatches
	HaltedDays       int                    `json:"halted_days"`
}

// DataSection notes data limitations.
type DataSection struct {
	Feed          string   `json:"feed"`
	Fills         int      `json:"fills"`
	FallbackFills int      `json:"fallback_priced_fills"`
	Notes         []string `json:"notes"`
}

// FinalReport builds the report for a session. When the session is still
// active it is an interim report (Complete=false). withBaseline also runs
// the strategy-only backtest over the same dates (slow; needs stored bars).
func (s *Service) FinalReport(ctx context.Context, sessionID string, withBaseline bool) (Final, error) {
	sess, st, err := s.Performance(ctx, sessionID)
	if err != nil {
		return Final{}, err
	}
	acct, err := s.d.AccountForSession(ctx, sess.ID)
	if err != nil {
		return Final{}, err
	}
	now := s.now()
	end := now
	if sess.EndedAt != nil {
		end = *sess.EndedAt
	}
	f := Final{Session: sess, GeneratedAt: now.UTC(), Stats: st,
		Complete: sess.Status == simulation.StatusCompleted || sess.Status == simulation.StatusAborted}

	// Strategy and AI.
	sigs, err := s.d.SignalsSince(ctx, sess.StartedAt)
	if err != nil {
		return f, err
	}
	f.Strategy.SignalOutcome = map[string]int{}
	seen := map[string]bool{}
	sigByUID := map[string]strategy.Signal{}
	for _, sg := range sigs {
		if sg.GeneratedAt.After(end) {
			continue
		}
		sigByUID[sg.UID] = sg
		key := sg.StrategyID + "@v" + itoa(sg.StrategyVersion) + "/" + sg.ParamsHash
		if !seen[key] {
			seen[key] = true
			f.Strategy.Strategies = append(f.Strategy.Strategies, key)
		}
		if sg.Action == strategy.ActionEnterLong {
			f.Strategy.EntrySignals++
		} else {
			f.Strategy.ExitSignals++
		}
		f.Strategy.SignalOutcome[sg.Status]++
		if sg.Status == "executed" || sg.Status == "accepted" {
			f.Strategy.Executed++
		}
	}
	sort.Strings(f.Strategy.Strategies)
	inRange := make([]strategy.Signal, 0, len(sigByUID))
	for _, sg := range sigs {
		if !sg.GeneratedAt.After(end) {
			inRange = append(inRange, sg)
		}
	}
	f.Strategy.ByStrategy = strategyResults(inRange, st.ByStrategy)

	ans, err := s.d.AnalysesSince(ctx, sess.StartedAt)
	if err != nil {
		return f, err
	}
	byModel := map[string]*ai.ModelStats{}
	var lat = map[string]int64{}
	var conf = map[string]float64{}
	var valid = map[string]int64{}
	for _, a := range ans {
		if a.CreatedAt.After(end) {
			continue
		}
		f.AI.Analyses++
		m := byModel[a.Model]
		if m == nil {
			m = &ai.ModelStats{Model: a.Model, PromptVersion: a.PromptVersion}
			byModel[a.Model] = m
		}
		m.Analyses++
		lat[a.Model] += a.LatencyMs
		if !a.Valid || a.Recommendation == nil {
			f.AI.Invalid++
			continue
		}
		valid[a.Model]++
		conf[a.Model] += a.Recommendation.Confidence
		switch a.Recommendation.Action {
		case ai.ActionBuy:
			m.Buys++
		case ai.ActionSell:
			m.Sells++
		case ai.ActionHold:
			m.Holds++
		default:
			m.NoActions++
		}
	}
	for name, m := range byModel {
		m.AvgLatencyMs = round(float64(lat[name]) / float64(m.Analyses))
		m.ValidRate = round(float64(valid[name]) / float64(m.Analyses))
		if valid[name] > 0 {
			m.AvgConfidence = round(conf[name] / float64(valid[name]))
		}
		f.AI.Models = append(f.AI.Models, *m)
	}
	sort.Slice(f.AI.Models, func(i, j int) bool { return f.AI.Models[i].Analyses > f.AI.Models[j].Analyses })

	// Risk.
	evs, err := s.d.RiskEventsBetween(ctx, sess.ID, sess.StartedAt, end.Add(time.Minute))
	if err != nil {
		return f, err
	}
	f.Risk.RejectionsByRule = map[string]int{}
	f.Risk.Halts = []simulation.RiskEvent{}
	haltDays := map[string]bool{}
	for _, e := range evs {
		switch e.Kind {
		case "entry_rejected", "order_rejected":
			f.Risk.Rejections++
			rule, _, _ := strings.Cut(e.Message, ":")
			f.Risk.RejectionsByRule[rule]++
			if rule == "ai_gate" {
				f.AI.Vetoes++
			}
		case "daily_loss_halt", "emergency_stop", "reconcile_mismatch":
			f.Risk.Halts = append(f.Risk.Halts, e)
			if e.Kind == "daily_loss_halt" {
				haltDays[performance.ExchangeDate(e.OccurredAt)] = true
			}
		}
	}
	f.Risk.HaltedDays = len(haltDays)

	// Approved-by-AI trades: trades whose entry signal had a valid BUY.
	trades, err := s.d.AllTrades(ctx, acct.ID)
	if err != nil {
		return f, err
	}
	for _, t := range trades {
		o, err := s.d.Order(ctx, t.EntryOrderID)
		if err != nil || o.SignalUID == "" {
			continue
		}
		if an, ok, err := s.d.AnalysisForSignal(ctx, o.SignalUID); err == nil && ok && an.Valid && an.Recommendation != nil && an.Recommendation.Action == ai.ActionBuy {
			f.AI.ApprovedCount++
			f.AI.ApprovedPnL += t.NetPnL
			if t.NetPnL > 0 {
				f.AI.ApprovedWins++
			}
		}
	}
	for _, sg := range sigByUID {
		if sg.Action == strategy.ActionEnterLong && strings.Contains(sg.StatusReason, "AI BUY") {
			f.AI.Approved++
		}
	}

	// Data quality.
	fills, err := s.d.AllFills(ctx, acct.ID)
	if err != nil {
		return f, err
	}
	f.Data.Feed = sess.Feed
	f.Data.Fills = len(fills)
	for _, fl := range fills {
		if fl.PriceSource != "quote" {
			f.Data.FallbackFills++
		}
	}
	f.Data.Notes = []string{}
	if strings.EqualFold(sess.Feed, "iex") {
		f.Data.Notes = append(f.Data.Notes, "Prices come from the free IEX feed (a small share of US volume): bars can have gaps and quotes can be wider or staler than the consolidated tape.")
	}
	if f.Data.FallbackFills > 0 {
		f.Data.Notes = append(f.Data.Notes, itoa(f.Data.FallbackFills)+" fills were priced from the latest bar plus an assumed spread because no fresh quote was available.")
	}
	f.Data.Notes = append(f.Data.Notes, "Fills are simulated: slippage, fees and partial fills follow the configured execution model, not a real order book.")

	if withBaseline && s.baseline != nil {
		syms := symbolsOf(trades, sigs)
		if len(syms) == 0 {
			f.BaselineError = "no symbols traded or signalled; nothing to compare"
		} else if b, err := s.baseline(ctx, performance.ExchangeDate(sess.StartedAt), performance.ExchangeDate(end), syms); err != nil {
			f.BaselineError = err.Error()
		} else {
			f.Baseline = b
		}
	}

	f.Disclaimers = []string{
		"This is a simulation with virtual money. Results do not include real market impact or real broker behaviour.",
		"A profitable 30-day result is not evidence of long-term profitability: the sample is small and market regimes change.",
		"The AI-assisted vs strategy-only comparison uses a backtest of the same strategy over the same dates; it shares the same data and execution assumptions, so treat differences as indicative.",
	}
	if !f.Complete {
		f.Disclaimers = append([]string{"Interim report: the session is still running."}, f.Disclaimers...)
	}
	return f, nil
}

// SaveFinal generates and stores the final report.
func (s *Service) SaveFinal(ctx context.Context, sessionID string, withBaseline bool) (Final, error) {
	f, err := s.FinalReport(ctx, sessionID, withBaseline)
	if err != nil {
		return f, err
	}
	return f, s.d.SaveReport(ctx, "rpt_"+f.Session.ID+"_final", f.Session.ID, "final", "", f, s.now())
}

func symbolsOf(trades []broker.Trade, sigs []strategy.Signal) []string {
	set := map[string]bool{}
	for _, t := range trades {
		set[t.Symbol] = true
	}
	for _, s := range sigs {
		set[s.Symbol] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func round(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

func itoa(i int) string { return strconv.Itoa(i) }

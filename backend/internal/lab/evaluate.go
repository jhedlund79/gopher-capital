package lab

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/backtest"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

const (
	minSideSessions = 3
	maxCurvePoints  = 300
	minSymbolBars   = 150 // about two sessions of 5-minute bars
	// ScoreRule explains Score.
	ScoreRule = "out-of-sample return % − 0.5 × out-of-sample max drawdown % + 0.25 × in-sample return %, × min(1, out-of-sample trades ÷ 20); failed gates subtract 100"
)

// Plan is the data an evaluation replays: the full stored history (bounded).
type Plan struct {
	Symbols     []string `json:"symbols"`
	From        string   `json:"from"`
	To          string   `json:"to"`
	InFrom      string   `json:"in_from"`
	InTo        string   `json:"in_to"`
	OutFrom     string   `json:"out_from"`
	OutTo       string   `json:"out_to"`
	InSessions  int      `json:"in_sessions"`
	OutSessions int      `json:"out_sessions"`
}

// validSymbol mirrors the backtest's symbol rule.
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

// Plan chooses the symbols and dates to replay: every stored symbol (the
// configured universe first, then by amount of data, at most MaxSymbols)
// over the whole stored range (at most MaxDays), split into in-sample and
// out-of-sample sessions.
func (l *Lab) Plan(ctx context.Context) (Plan, error) {
	if l.cfg.Coverage == nil {
		return Plan{}, ErrNoHistory
	}
	cov, err := l.cfg.Coverage(ctx)
	if err != nil {
		return Plan{}, fmt.Errorf("read stored history: %w", err)
	}
	by := map[string]Coverage{}
	for _, c := range cov {
		if !validSymbol(c.Symbol) || c.Bars < minSymbolBars {
			continue
		}
		cur, ok := by[c.Symbol]
		if !ok || c.Bars > cur.Bars { // several feeds: keep the richest
			by[c.Symbol] = c
		}
	}
	if len(by) == 0 {
		return Plan{}, ErrNoHistory
	}
	rank := map[string]int{}
	if l.cfg.Universe != nil {
		for i, s := range l.cfg.Universe() {
			if _, ok := rank[s]; !ok {
				rank[s] = i + 1
			}
		}
	}
	syms := make([]string, 0, len(by))
	for s := range by {
		syms = append(syms, s)
	}
	sort.Slice(syms, func(i, j int) bool {
		a, b := syms[i], syms[j]
		ra, rb := rank[a], rank[b]
		if (ra > 0) != (rb > 0) {
			return ra > 0
		}
		if ra != rb {
			return ra < rb
		}
		if by[a].Bars != by[b].Bars {
			return by[a].Bars > by[b].Bars
		}
		return a < b
	})
	if len(syms) > l.cfg.MaxSymbols {
		syms = syms[:l.cfg.MaxSymbols]
	}
	var first, last time.Time
	for _, s := range syms {
		c := by[s]
		if first.IsZero() || c.First.Before(first) {
			first = c.First
		}
		if c.Last.After(last) {
			last = c.Last
		}
	}
	to := market.ExchangeDate(last)
	toT, _ := time.ParseInLocation(time.DateOnly, to, market.Exchange)
	if earliest := toT.AddDate(0, 0, -l.cfg.MaxDays); first.Before(earliest) {
		first = earliest
	}
	from := market.ExchangeDate(first)
	fromT, _ := time.ParseInLocation(time.DateOnly, from, market.Exchange)
	cal, err := l.cfg.Source.StoredCalendar(ctx, fromT, toT.AddDate(0, 0, 1))
	if err != nil {
		return Plan{}, err
	}
	var days []string
	for _, s := range cal.Sessions() {
		if s.Date >= from && s.Date <= to {
			days = append(days, s.Date)
		}
	}
	if len(days) < 2*minSideSessions {
		return Plan{}, fmt.Errorf("%w (%d stored sessions; at least %d are needed)", ErrNoHistory, len(days), 2*minSideSessions)
	}
	out := max(int(math.Round(float64(len(days))*float64(l.cfg.OOSPct)/100)), minSideSessions)
	in := len(days) - out
	if in < minSideSessions {
		in, out = minSideSessions, len(days)-minSideSessions
	}
	slices.Sort(syms)
	return Plan{Symbols: syms, From: days[0], To: days[len(days)-1], InFrom: days[0], InTo: days[in-1],
		OutFrom: days[in], OutTo: days[len(days)-1], InSessions: in, OutSessions: out}, nil
}

// evaluate replays st on the plan's in-sample and out-of-sample ranges.
// The caller holds the evaluation semaphore.
func (l *Lab) evaluate(ctx context.Context, st strategy.Strategy, progress func(string)) (Evaluation, error) {
	began := l.cfg.Now()
	p, err := l.Plan(ctx)
	if err != nil {
		return Evaluation{}, err
	}
	ev := Evaluation{StrategyID: st.ID(), SpecHash: st.ParamsHash(), Symbols: p.Symbols, From: p.From, To: p.To,
		OOSPct: l.cfg.OOSPct, ScoreRule: ScoreRule, Reasons: []string{}, Warnings: []string{}}
	for _, part := range []struct {
		label    string
		from, to string
		sessions int
		seg      *Segment
	}{
		{"in-sample", p.InFrom, p.InTo, p.InSessions, &ev.InSample},
		{"out-of-sample", p.OutFrom, p.OutTo, p.OutSessions, &ev.OutOfSample},
	} {
		if progress != nil {
			progress(st.Name() + " · " + part.label)
		}
		cfg := l.cfg.BaseConfig()
		cfg.Strategy, cfg.Strategies, cfg.Default = nil, []strategy.Strategy{st}, []string{st.ID()}
		cfg.RunID, cfg.AIGate, cfg.Progress = backtest.NewRunID(), nil, nil
		name := "Lab · " + st.Name() + " · " + part.label
		if len(name) > 100 {
			name = name[:100]
		}
		req := backtest.Request{Name: name, Symbols: p.Symbols, From: part.from, To: part.to, Strategies: []string{st.ID()}}
		res, err := backtest.Run(ctx, l.cfg.Source, l.cfg.NewScratch, cfg, req)
		if err != nil {
			return ev, fmt.Errorf("%s replay: %w", part.label, err)
		}
		if l.cfg.SaveBacktest != nil {
			if err := l.cfg.SaveBacktest(ctx, res); err != nil {
				return ev, err
			}
		}
		ev.Feed = res.Feed
		*part.seg = Segment{RunID: res.ID, From: part.from, To: part.to, Sessions: part.sessions,
			Metrics: metricsOf(res.Metrics), Equity: downsample(res.Equity, maxCurvePoints)}
		for _, w := range res.Warnings {
			if !slices.Contains(ev.Warnings, w) && len(ev.Warnings) < 10 {
				ev.Warnings = append(ev.Warnings, w)
			}
		}
	}
	ev.Score, ev.Passed, ev.Reasons = Score(ev.InSample.Metrics, ev.OutOfSample.Metrics, l.cfg.Gates)
	ev.EvaluatedAt = l.cfg.Now().UTC()
	ev.DurationMs = l.cfg.Now().Sub(began).Milliseconds()
	return ev, nil
}

// Score ranks a walk-forward result and checks the gates. It is pure.
func Score(in, out Metrics, g Gates) (float64, bool, []string) {
	reasons := []string{}
	if n := in.Trades + out.Trades; n < g.MinTrades {
		reasons = append(reasons, fmt.Sprintf("only %d trades in total (need %d)", n, g.MinTrades))
	}
	if out.Trades < g.MinOOSTrades {
		reasons = append(reasons, fmt.Sprintf("only %d out-of-sample trades (need %d)", out.Trades, g.MinOOSTrades))
	}
	if g.RequireOOSProfit && out.NetPnL <= 0 {
		reasons = append(reasons, fmt.Sprintf("out-of-sample net P&L %s is not positive", out.NetPnL))
	}
	if g.RequireISProfit && in.NetPnL <= 0 {
		reasons = append(reasons, fmt.Sprintf("in-sample net P&L %s is not positive", in.NetPnL))
	}
	if out.Losses > 0 && out.ProfitFactor < g.MinOOSProfitFactor {
		reasons = append(reasons, fmt.Sprintf("out-of-sample profit factor %.2f is below %.2f", out.ProfitFactor, g.MinOOSProfitFactor))
	}
	if g.MaxOOSDrawdownPct > 0 && out.MaxDrawdownPct > g.MaxOOSDrawdownPct {
		reasons = append(reasons, fmt.Sprintf("out-of-sample drawdown %.2f%% exceeds %.2f%%", out.MaxDrawdownPct, g.MaxOOSDrawdownPct))
	}
	conf := math.Min(1, float64(out.Trades)/20)
	s := (out.ReturnPct - 0.5*out.MaxDrawdownPct + 0.25*in.ReturnPct) * conf
	if len(reasons) > 0 {
		s -= 100
	}
	return math.Round(s*1000) / 1000, len(reasons) == 0, reasons
}

// downsample keeps at most n points, always including the first and last.
func downsample(pts []backtest.EquityPoint, n int) []backtest.EquityPoint {
	if len(pts) <= n || n < 2 {
		return slices.Clone(pts)
	}
	out := make([]backtest.EquityPoint, 0, n)
	step := float64(len(pts)-1) / float64(n-1)
	for i := range n {
		out = append(out, pts[int(math.Round(float64(i)*step))])
	}
	return out
}

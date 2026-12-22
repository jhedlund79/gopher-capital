package backtest

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
	"github.com/jhedlund79/gopher-capital/backend/internal/risk"
)

// VariantCurrent is the variant name for the current settings and
// strategy parameters.
const VariantCurrent = "current"

// Variants that switch one protection rule on over the current settings, so
// it can be tested before it is used (D-063, D-064).
const (
	VariantRisingStop   = "rising_stop"
	VariantLimitSimilar = "limit_similar"
)

// Comparison bounds: a comparison is at most MaxVariants variants, each
// replayed once, or twice per held-out period (at most MaxFolds), plus at
// most two AI runs, so at most 34 backtests on parts of the range.
const (
	MaxVariants = 4
	MinOOSPct   = 10
	MaxOOSPct   = 50
	MaxFolds    = 4
	// minSplitSessions is the fewest sessions each side of a split needs.
	minSplitSessions = 3
	// maxCurvePoints bounds each stored equity curve in a comparison.
	maxCurvePoints = 300
)

// AIVerdict is a stored local-AI review of one entry signal.
type AIVerdict struct {
	Allowed bool
	Reason  string
}

// CompareRequest runs several variants over the same data.
type CompareRequest struct {
	Request
	// Variants are profile IDs and/or "current" (1 to MaxVariants, unique).
	Variants []string `json:"variants"`
	// OOSPct, when non-zero, holds out the last OOSPct% of sessions: every
	// variant is replayed on the in-sample part and, separately, on the
	// out-of-sample part. The variant with the best in-sample result is
	// marked as the one a walk-forward selection would have chosen.
	OOSPct int `json:"oos_pct,omitempty"`
	// Folds, when above 1, repeats that check over several windows that roll
	// forward through the range, so one lucky or unlucky held-out period does
	// not decide (D-065). It needs OOSPct.
	Folds int `json:"folds,omitempty"`
	// AICompare replays the current settings with and without stored local
	// AI reviews as a gate (never calling a model).
	AICompare bool `json:"ai_compare,omitempty"`
}

// Validate checks the comparison shape.
func (c CompareRequest) Validate() error {
	if err := c.Request.Validate(); err != nil {
		return err
	}
	if c.Profile != "" {
		return errors.New("use variants instead of profile in a comparison")
	}
	if len(c.Variants) == 0 && !c.AICompare {
		return errors.New("choose at least one variant or the AI comparison")
	}
	if len(c.Variants) > MaxVariants {
		return fmt.Errorf("at most %d variants", MaxVariants)
	}
	seen := map[string]bool{}
	for _, v := range c.Variants {
		if v == "" || seen[v] {
			return fmt.Errorf("variant %q is empty or repeated", v)
		}
		seen[v] = true
	}
	if c.OOSPct != 0 && (c.OOSPct < MinOOSPct || c.OOSPct > MaxOOSPct) {
		return fmt.Errorf("out-of-sample share must be 0 or between %d%% and %d%%", MinOOSPct, MaxOOSPct)
	}
	if c.Folds < 0 || c.Folds > MaxFolds {
		return fmt.Errorf("held-out periods must be 1 to %d", MaxFolds)
	}
	if c.Folds > 1 && c.OOSPct == 0 {
		return errors.New("several held-out periods need an out-of-sample share")
	}
	return nil
}

// Segment is one replay inside a comparison.
type Segment struct {
	RunID      string        `json:"run_id"`
	From       string        `json:"from"`
	To         string        `json:"to"`
	ParamsHash string        `json:"params_hash"`
	Params     any           `json:"params"`
	Limits     risk.Limits   `json:"limits"`
	Metrics    Metrics       `json:"metrics"`
	Equity     []EquityPoint `json:"equity"` // downsampled to at most 300 points
}

// CompareRow is one variant's results.
type CompareRow struct {
	Variant     string   `json:"variant"`
	Label       string   `json:"label"`
	Full        *Segment `json:"full,omitempty"`          // no split
	InSample    *Segment `json:"in_sample,omitempty"`     // with a split
	OutOfSample *Segment `json:"out_of_sample,omitempty"` // with a split
	// Folds and HeldOut are set with several held-out periods, in the order
	// of Comparison.Folds.
	Folds   []FoldResult `json:"folds,omitempty"`
	HeldOut *HeldOut     `json:"held_out,omitempty"`
}

// FoldResult is one variant's two replays in one window.
type FoldResult struct {
	InSample    *Segment `json:"in_sample"`
	OutOfSample *Segment `json:"out_of_sample"`
}

// HeldOut adds up results over the held-out periods. Each period starts
// again from the starting capital, so the P&Ls are summed, not compounded.
type HeldOut struct {
	NetPnL     money.Cents `json:"net_pnl_cents"`
	Trades     int         `json:"trades"`
	Periods    int         `json:"periods"`
	Profitable int         `json:"profitable_periods"`
	// WithoutBest is the total without the best period: a gain that turns
	// into a loss here came from one stretch of market.
	WithoutBest money.Cents `json:"without_best_cents"`
}

func sumHeldOut(segs []*Segment) *HeldOut {
	h := &HeldOut{}
	best := money.Cents(math.MinInt64)
	for _, s := range segs {
		if s == nil {
			continue
		}
		h.Periods++
		h.NetPnL += s.Metrics.NetPnL
		h.Trades += s.Metrics.Trades
		if s.Metrics.NetPnL > 0 {
			h.Profitable++
		}
		best = max(best, s.Metrics.NetPnL)
	}
	if h.Periods > 0 {
		h.WithoutBest = h.NetPnL - best
	}
	return h
}

// Split describes a walk-forward (in-sample / out-of-sample) split.
type Split struct {
	OOSPct      int    `json:"oos_pct"`
	InFrom      string `json:"in_from"`
	InTo        string `json:"in_to"`
	OutFrom     string `json:"out_from"`
	OutTo       string `json:"out_to"`
	InSessions  int    `json:"in_sessions"`
	OutSessions int    `json:"out_sessions"`
	// Selected is the variant a walk-forward selection picks: the best
	// in-sample net P&L (ties: smaller drawdown, then listed order).
	Selected string `json:"selected,omitempty"`
	Rule     string `json:"rule"`
}

// AIComparison replays the current settings with and without stored local
// AI reviews.
type AIComparison struct {
	Available bool `json:"available"`
	// Reason explains why the comparison is unavailable (or its caveats).
	Reason string `json:"reason"`
	// StoredReviews is how many stored reviews exist for signals in range.
	StoredReviews int      `json:"stored_reviews"`
	WithoutAI     *Segment `json:"without_ai,omitempty"`
	WithAI        *Segment `json:"with_ai,omitempty"`
}

// Comparison is a stored comparison study.
type Comparison struct {
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	CreatedAt time.Time      `json:"created_at"`
	Request   CompareRequest `json:"request"`
	Rows      []CompareRow   `json:"rows"`
	Split     *Split         `json:"split,omitempty"` // one held-out period
	Folds     []Split        `json:"folds,omitempty"` // several, oldest first
	// WalkForward follows the selected variant of each window through its
	// held-out period (set with Folds).
	WalkForward *HeldOut      `json:"walk_forward,omitempty"`
	AI          *AIComparison `json:"ai,omitempty"`
	Warnings    []string      `json:"warnings"`
	DurationMs  int64         `json:"duration_ms"`
}

// ComparisonSummary is the list view of a comparison.
type ComparisonSummary struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Symbols   []string  `json:"symbols"`
	Variants  []string  `json:"variants"`
	OOSPct    int       `json:"oos_pct"`
	Folds     int       `json:"folds,omitempty"`
	AI        bool      `json:"ai_compare"`
	// Best is the variant with the best headline result (out-of-sample
	// when split), for the list view.
	Best string `json:"best,omitempty"`
}

// Summary returns the list view.
func (c Comparison) Summary() ComparisonSummary {
	s := ComparisonSummary{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt, From: c.Request.From, To: c.Request.To,
		Symbols: c.Request.Symbols, Variants: c.Request.Variants, OOSPct: c.Request.OOSPct, Folds: len(c.Folds), AI: c.Request.AICompare}
	if s.Variants == nil {
		s.Variants = []string{}
	}
	best := math.MinInt64
	for _, r := range c.Rows {
		seg := r.Full
		if seg == nil {
			seg = r.OutOfSample
		}
		switch {
		case r.HeldOut != nil && int(r.HeldOut.NetPnL) > best:
			best, s.Best = int(r.HeldOut.NetPnL), r.Variant
		case seg != nil && int(seg.Metrics.NetPnL) > best:
			best, s.Best = int(seg.Metrics.NetPnL), r.Variant
		}
	}
	return s
}

// CompareStore persists comparisons.
type CompareStore interface {
	SaveComparison(ctx context.Context, c Comparison) error
	ListComparisons(ctx context.Context, limit int) ([]json.RawMessage, error)
	GetComparison(ctx context.Context, id string) (json.RawMessage, error)
}

// Compare begins a comparison in the background.
func (m *Manager) Compare(req CompareRequest, fetch bool) (Job, error) {
	if m.cfg.Comparisons == nil {
		return Job{}, errors.New("comparisons are not configured")
	}
	if err := req.Validate(); err != nil {
		return Job{}, err
	}
	base := m.cfg.Config()
	for _, v := range req.Variants {
		if _, _, err := m.resolve(base, v); err != nil {
			return Job{}, err
		}
	}
	cp := req
	cp.Variants = slices.Clone(req.Variants)
	job, ctx, err := m.begin("compare", req.Request, &cp, fetch)
	if err != nil {
		return Job{}, err
	}
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		log := m.cfg.Logger.With("comparison", job.ID)
		if fetch && m.cfg.Prepare != nil {
			if err := m.cfg.Prepare(ctx, req.Request); err != nil {
				m.finish(log, err)
				return
			}
			m.update(func(j *Job) { j.Status = "running" })
		}
		c, err := m.runCompare(ctx, job.ID, cp, log)
		if err == nil {
			err = m.cfg.Comparisons.SaveComparison(ctx, c)
		}
		m.finish(log, err)
		if err == nil {
			log.Info("comparison done", "rows", len(c.Rows), "ms", c.DurationMs)
		}
	}()
	return job, nil
}

// ListComparisons returns stored comparison summaries, newest first.
func (m *Manager) ListComparisons(ctx context.Context, limit int) ([]json.RawMessage, error) {
	if m.cfg.Comparisons == nil {
		return nil, nil
	}
	return m.cfg.Comparisons.ListComparisons(ctx, limit)
}

// GetComparison returns a stored comparison.
func (m *Manager) GetComparison(ctx context.Context, id string) (json.RawMessage, error) {
	if m.cfg.Comparisons == nil {
		return nil, ErrNotFound
	}
	return m.cfg.Comparisons.GetComparison(ctx, id)
}

// step is one planned replay.
type step struct {
	variant string
	label   string
	part    string // full | in_sample | out_of_sample | without_ai | with_ai
	from    string
	to      string
	fold    int // index into Comparison.Folds
}

var partLabels = map[string]string{"full": "", "in_sample": "in-sample", "out_of_sample": "out-of-sample",
	"without_ai": "without AI", "with_ai": "AI gate (stored reviews)"}

func (m *Manager) runCompare(ctx context.Context, id string, req CompareRequest, log *slog.Logger) (Comparison, error) {
	began := time.Now()
	c := Comparison{ID: id, Name: req.Name, CreatedAt: began.UTC(), Request: req, Rows: []CompareRow{}, Warnings: []string{}}
	if c.Name == "" {
		c.Name = "Comparison " + req.From + " → " + req.To
	}
	base := m.cfg.Config()
	_, splitFrom, err := SplitScope(base, req.Symbols, req.From)
	if err != nil {
		return c, err
	}
	base.Splits = splitsOnce(base.Splits, splitFrom, req.To)

	// Plan the replays.
	var plan []step
	labels := map[string]string{}
	for _, v := range req.Variants {
		_, label, err := m.resolve(base, v)
		if err != nil {
			return c, err
		}
		labels[v] = label
	}
	if req.OOSPct > 0 {
		folds, err := m.split(ctx, req)
		if err != nil {
			return c, err
		}
		if len(folds) == 1 {
			c.Split = &folds[0]
		} else {
			c.Folds = folds
		}
		for i, sp := range folds {
			for _, v := range req.Variants {
				plan = append(plan, step{v, labels[v], "in_sample", sp.InFrom, sp.InTo, i})
			}
			for _, v := range req.Variants {
				plan = append(plan, step{v, labels[v], "out_of_sample", sp.OutFrom, sp.OutTo, i})
			}
		}
	} else {
		for _, v := range req.Variants {
			plan = append(plan, step{v, labels[v], "full", req.From, req.To, 0})
		}
	}
	var verdicts map[string]AIVerdict
	if req.AICompare {
		c.AI = &AIComparison{}
		if err := m.planAI(ctx, req, c.AI, &verdicts); err != nil {
			return c, err
		}
		if c.AI.Available {
			// Reuse the current-settings full run when there is one.
			if !(slices.Contains(req.Variants, VariantCurrent) && req.OOSPct == 0) {
				plan = append(plan, step{VariantCurrent, "Current settings", "without_ai", req.From, req.To, 0})
			}
			plan = append(plan, step{VariantCurrent, "Current settings", "with_ai", req.From, req.To, 0})
		}
	}
	m.update(func(j *Job) { j.StepsTotal = len(plan) })

	rows := map[string]*CompareRow{}
	for _, v := range req.Variants {
		rows[v] = &CompareRow{Variant: v, Label: labels[v]}
		if len(c.Folds) > 0 {
			rows[v].Folds = make([]FoldResult, len(c.Folds))
		}
	}
	var dataWarnings []string
	for i, st := range plan {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		stepName := st.label
		if pl := partLabels[st.part]; pl != "" {
			stepName += " · " + pl
			if len(c.Folds) > 0 && (st.part == "in_sample" || st.part == "out_of_sample") {
				stepName += fmt.Sprintf(" %d of %d", st.fold+1, len(c.Folds))
			}
		}
		m.update(func(j *Job) { j.Step, j.StepsDone, j.Done, j.Total = stepName, i, 0, 0 })
		cfg, _, err := m.resolve(base, st.variant)
		if err != nil {
			return c, err
		}
		cfg.RunID = NewRunID()
		cfg.Progress = func(done, total int) { m.update(func(j *Job) { j.Done, j.Total = done, total }) }
		if st.part == "with_ai" {
			cfg.AIGate = func(uid string) (bool, string, bool) {
				v, ok := verdicts[uid]
				return v.Allowed, v.Reason, ok
			}
		}
		sub := req.Request
		sub.From, sub.To = st.from, st.to
		if st.variant != VariantCurrent {
			sub.Profile = st.variant
		}
		sub.Name = c.Name + " · " + stepName
		if len(sub.Name) > 100 {
			sub.Name = sub.Name[:100]
		}
		log.Info("comparison step", "step", stepName, "from", st.from, "to", st.to)
		res, err := Run(ctx, m.cfg.Source, m.cfg.NewScratch, cfg, sub)
		if err != nil {
			return c, fmt.Errorf("%s: %w", stepName, err)
		}
		if err := m.cfg.Store.SaveResult(ctx, res); err != nil {
			return c, err
		}
		for _, w := range res.dataWarnings {
			if !slices.Contains(dataWarnings, w) {
				dataWarnings = append(dataWarnings, w)
			}
		}
		seg := &Segment{RunID: res.ID, From: st.from, To: st.to, ParamsHash: res.ParamsHash, Params: res.Params,
			Limits: res.Limits, Metrics: res.Metrics, Equity: downsample(res.Equity, maxCurvePoints)}
		part, inFold := st.part, len(c.Folds) > 0
		switch {
		case inFold && part == "in_sample":
			rows[st.variant].Folds[st.fold].InSample = seg
		case inFold && part == "out_of_sample":
			rows[st.variant].Folds[st.fold].OutOfSample = seg
		case part == "full":
			rows[st.variant].Full = seg
		case part == "in_sample":
			rows[st.variant].InSample = seg
		case part == "out_of_sample":
			rows[st.variant].OutOfSample = seg
		case part == "without_ai":
			c.AI.WithoutAI = seg
		case part == "with_ai":
			c.AI.WithAI = seg
		}
	}
	m.update(func(j *Job) { j.StepsDone = len(plan) })
	for _, v := range req.Variants {
		r := rows[v]
		if len(r.Folds) > 0 {
			outs := make([]*Segment, len(r.Folds))
			for i, f := range r.Folds {
				outs[i] = f.OutOfSample
			}
			r.HeldOut = sumHeldOut(outs)
		}
		c.Rows = append(c.Rows, *r)
	}
	if c.AI != nil && c.AI.Available {
		if c.AI.WithoutAI == nil {
			c.AI.WithoutAI = rows[VariantCurrent].Full
		}
		if g := c.AI.WithAI.Metrics.AIGate; g == nil || g.Reviewed == 0 {
			c.AI.Available, c.AI.WithAI = false, nil
			c.AI.Reason = "Stored AI reviews exist for this period, but none match the signals replayed here (they were made for different symbols or strategy parameters), so there is nothing to compare."
		} else {
			c.AI.Reason = fmt.Sprintf("%d of %d entry signals had a stored AI review (%d vetoed). Signals without a stored review were decided by the strategy and risk rules alone.",
				g.Reviewed, g.Reviewed+g.Missing, g.Vetoed)
		}
	}
	if c.Split != nil {
		c.Split.Selected = selectInSample(c.Rows, func(r CompareRow) *Segment { return r.InSample })
	}
	if len(c.Folds) > 0 && len(c.Rows) > 0 {
		var picked []*Segment
		for i := range c.Folds {
			sel := selectInSample(c.Rows, func(r CompareRow) *Segment { return r.Folds[i].InSample })
			c.Folds[i].Selected = sel
			picked = append(picked, rows[sel].Folds[i].OutOfSample)
		}
		c.WalkForward = sumHeldOut(picked)
	}
	c.Warnings = append(dataWarnings, compareWarnings(c)...)
	if c.Warnings == nil {
		c.Warnings = []string{}
	}
	c.DurationMs = time.Since(began).Milliseconds()
	return c, nil
}

// planAI checks whether stored AI reviews exist for the range.
func (m *Manager) planAI(ctx context.Context, req CompareRequest, out *AIComparison, verdicts *map[string]AIVerdict) error {
	if m.cfg.StoredAI == nil {
		out.Reason = "Stored AI reviews are not available in this build."
		return nil
	}
	from, _ := time.ParseInLocation(time.DateOnly, req.From, market.Exchange)
	to, _ := time.ParseInLocation(time.DateOnly, req.To, market.Exchange)
	v, err := m.cfg.StoredAI(ctx, from, to.AddDate(0, 0, 1))
	if err != nil {
		return fmt.Errorf("load stored AI reviews: %w", err)
	}
	out.StoredReviews = len(v)
	if len(v) == 0 {
		out.Reason = "No stored local-AI reviews exist for signals in this period. The AI only reviews signals the forward simulation sees live, and a backtest never calls a model, so this comparison is unavailable."
		return nil
	}
	out.Available, *verdicts = true, v
	return nil
}

// split divides the range's stored sessions into in-sample and out-of-sample
// parts: one split of the whole range, or one per window with Folds.
func (m *Manager) split(ctx context.Context, req CompareRequest) ([]Split, error) {
	from, _ := time.ParseInLocation(time.DateOnly, req.From, market.Exchange)
	to, _ := time.ParseInLocation(time.DateOnly, req.To, market.Exchange)
	cal, err := m.cfg.Source.StoredCalendar(ctx, from, to.AddDate(0, 0, 1))
	if err != nil {
		return nil, err
	}
	if !cal.Covers(req.From) || !cal.Covers(req.To) {
		return nil, fmt.Errorf("the stored market calendar does not cover %s..%s: download history first", req.From, req.To)
	}
	var days []string
	for _, s := range cal.Sessions() {
		if s.Date >= req.From && s.Date <= req.To {
			days = append(days, s.Date)
		}
	}
	return splitDays(days, req.OOSPct, max(req.Folds, 1))
}

// splitDays cuts days into folds windows of the same length. Each window
// holds out its last oosPct%, and the next window starts one held-out part
// later, so the held-out parts follow each other without overlap up to the
// last day.
func splitDays(days []string, oosPct, folds int) ([]Split, error) {
	share := float64(oosPct) / 100
	window := float64(len(days)) / (1 + float64(folds-1)*share)
	out := max(int(math.Round(window*share)), minSplitSessions)
	in := len(days) - folds*out
	if in < minSplitSessions {
		if folds > 1 {
			return nil, fmt.Errorf("%d trading sessions are too few for %d held-out periods: each part needs at least %d. Use a longer range or fewer periods", len(days), folds, minSplitSessions)
		}
		return nil, fmt.Errorf("%d trading sessions are too few to split: each side needs at least %d", len(days), minSplitSessions)
	}
	var list []Split
	for i := range folds {
		from, cut := i*out, i*out+in
		list = append(list, Split{OOSPct: oosPct, InFrom: days[from], InTo: days[cut-1], OutFrom: days[cut], OutTo: days[cut+out-1],
			InSessions: in, OutSessions: out, Rule: "best in-sample net P&L (ties: smaller drawdown)"})
	}
	return list, nil
}

// selectInSample picks the variant a walk-forward selection would choose.
func selectInSample(rows []CompareRow, inSample func(CompareRow) *Segment) string {
	best := -1
	for i, r := range rows {
		if inSample(r) == nil {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		a, b := inSample(r).Metrics, inSample(rows[best]).Metrics
		if a.NetPnL > b.NetPnL || (a.NetPnL == b.NetPnL && a.MaxDrawdown < b.MaxDrawdown) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	return rows[best].Variant
}

func compareWarnings(c Comparison) []string {
	out := []string{}
	trades := 0
	for _, r := range c.Rows {
		for _, s := range []*Segment{r.Full, r.InSample, r.OutOfSample} {
			if s != nil {
				trades += s.Metrics.Trades
			}
		}
		if r.HeldOut != nil {
			trades += r.HeldOut.Trades
		}
	}
	if len(c.Rows) > 0 && trades == 0 {
		out = append(out, "No variant traded in this period, so the comparison says nothing about which is better. Try a longer range or more symbols.")
	} else if len(c.Rows) > 0 && trades < 10*len(c.Rows) {
		out = append(out, fmt.Sprintf("Only %d trades across all variants: differences this small are mostly noise.", trades))
	}
	if h := c.WalkForward; h != nil && h.Trades > 0 {
		switch {
		case h.NetPnL <= 0:
			out = append(out, fmt.Sprintf("Always using the best variant so far lost money over the %d held-out periods: picking from past results did not work here.", h.Periods))
		case 2*h.Profitable <= h.Periods:
			out = append(out, fmt.Sprintf("Only %d of %d held-out periods made money: the total depends on a few good stretches.", h.Profitable, h.Periods))
		case h.WithoutBest <= 0:
			out = append(out, "Without its best held-out period the walk-forward result is not a profit: one stretch of market made it.")
		}
	}
	if c.Split != nil && c.Split.Selected != "" {
		for _, r := range c.Rows {
			if r.Variant == c.Split.Selected && r.OutOfSample != nil && r.InSample != nil &&
				r.InSample.Metrics.NetPnL > 0 && r.OutOfSample.Metrics.NetPnL < 0 {
				out = append(out, fmt.Sprintf("%s won in-sample but lost money out-of-sample: its in-sample edge did not hold up.", r.Label))
			}
		}
	}
	return out
}

// downsample keeps at most n points, always including the first and last.
func downsample(pts []EquityPoint, n int) []EquityPoint {
	if len(pts) <= n || n < 2 {
		return slices.Clone(pts)
	}
	out := make([]EquityPoint, 0, n)
	step := float64(len(pts)-1) / float64(n-1)
	for i := range n {
		out = append(out, pts[int(math.Round(float64(i)*step))])
	}
	return out
}

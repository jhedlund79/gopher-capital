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

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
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
// replayed once (or twice with an out-of-sample split), plus at most two AI
// runs, so at most 10 backtests.
const (
	MaxVariants = 4
	MinOOSPct   = 10
	MaxOOSPct   = 50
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
	ID         string         `json:"id"`
	Name       string         `json:"name"`
	CreatedAt  time.Time      `json:"created_at"`
	Request    CompareRequest `json:"request"`
	Rows       []CompareRow   `json:"rows"`
	Split      *Split         `json:"split,omitempty"`
	AI         *AIComparison  `json:"ai,omitempty"`
	Warnings   []string       `json:"warnings"`
	DurationMs int64          `json:"duration_ms"`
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
	AI        bool      `json:"ai_compare"`
	// Best is the variant with the best headline result (out-of-sample
	// when split), for the list view.
	Best string `json:"best,omitempty"`
}

// Summary returns the list view.
func (c Comparison) Summary() ComparisonSummary {
	s := ComparisonSummary{ID: c.ID, Name: c.Name, CreatedAt: c.CreatedAt, From: c.Request.From, To: c.Request.To,
		Symbols: c.Request.Symbols, Variants: c.Request.Variants, OOSPct: c.Request.OOSPct, AI: c.Request.AICompare}
	if s.Variants == nil {
		s.Variants = []string{}
	}
	best := math.MinInt64
	for _, r := range c.Rows {
		seg := r.Full
		if seg == nil {
			seg = r.OutOfSample
		}
		if seg != nil && int(seg.Metrics.NetPnL) > best {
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
		sp, err := m.split(ctx, req)
		if err != nil {
			return c, err
		}
		c.Split = sp
		for _, v := range req.Variants {
			plan = append(plan, step{v, labels[v], "in_sample", sp.InFrom, sp.InTo})
		}
		for _, v := range req.Variants {
			plan = append(plan, step{v, labels[v], "out_of_sample", sp.OutFrom, sp.OutTo})
		}
	} else {
		for _, v := range req.Variants {
			plan = append(plan, step{v, labels[v], "full", req.From, req.To})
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
				plan = append(plan, step{VariantCurrent, "Current settings", "without_ai", req.From, req.To})
			}
			plan = append(plan, step{VariantCurrent, "Current settings", "with_ai", req.From, req.To})
		}
	}
	m.update(func(j *Job) { j.StepsTotal = len(plan) })

	rows := map[string]*CompareRow{}
	for _, v := range req.Variants {
		rows[v] = &CompareRow{Variant: v, Label: labels[v]}
	}
	for i, st := range plan {
		if err := ctx.Err(); err != nil {
			return c, err
		}
		stepName := st.label
		if pl := partLabels[st.part]; pl != "" {
			stepName += " · " + pl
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
		seg := &Segment{RunID: res.ID, From: st.from, To: st.to, ParamsHash: res.ParamsHash, Params: res.Params,
			Limits: res.Limits, Metrics: res.Metrics, Equity: downsample(res.Equity, maxCurvePoints)}
		switch st.part {
		case "full":
			rows[st.variant].Full = seg
		case "in_sample":
			rows[st.variant].InSample = seg
		case "out_of_sample":
			rows[st.variant].OutOfSample = seg
		case "without_ai":
			c.AI.WithoutAI = seg
		case "with_ai":
			c.AI.WithAI = seg
		}
	}
	m.update(func(j *Job) { j.StepsDone = len(plan) })
	for _, v := range req.Variants {
		c.Rows = append(c.Rows, *rows[v])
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
		c.Split.Selected = selectInSample(c.Rows)
	}
	c.Warnings = compareWarnings(c)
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

// split divides the range's stored sessions into in-sample and out-of-sample.
func (m *Manager) split(ctx context.Context, req CompareRequest) (*Split, error) {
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
	out := int(math.Round(float64(len(days)) * float64(req.OOSPct) / 100))
	out = max(out, minSplitSessions)
	in := len(days) - out
	if in < minSplitSessions {
		return nil, fmt.Errorf("%d trading sessions are too few to split: each side needs at least %d", len(days), minSplitSessions)
	}
	return &Split{OOSPct: req.OOSPct, InFrom: days[0], InTo: days[in-1], OutFrom: days[in], OutTo: days[len(days)-1],
		InSessions: in, OutSessions: out, Rule: "best in-sample net P&L (ties: smaller drawdown)"}, nil
}

// selectInSample picks the variant a walk-forward selection would choose.
func selectInSample(rows []CompareRow) string {
	best := -1
	for i, r := range rows {
		if r.InSample == nil {
			continue
		}
		if best < 0 {
			best = i
			continue
		}
		a, b := r.InSample.Metrics, rows[best].InSample.Metrics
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
	}
	if len(c.Rows) > 0 && trades == 0 {
		out = append(out, "No variant traded in this period, so the comparison says nothing about which is better. Try a longer range or more symbols.")
	} else if len(c.Rows) > 0 && trades < 10*len(c.Rows) {
		out = append(out, fmt.Sprintf("Only %d trades across all variants: differences this small are mostly noise.", trades))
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

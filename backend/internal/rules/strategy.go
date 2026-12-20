package rules

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/strategy"
)

// Strategy is a compiled rule spec. It implements strategy.Strategy and is
// pure: the same bars always give the same verdict.
type Strategy struct {
	spec   Spec
	hash   string
	id     string
	warmup int
}

var _ strategy.Strategy = (*Strategy)(nil)

// Compile validates a spec and builds its strategy.
func Compile(s Spec) (*Strategy, error) {
	s.canonicalize()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	w := 2
	for _, c := range s.conditions() {
		for _, o := range []Operand{c.Left, c.Right} {
			// +1: crosses (and the state replay) look at the previous bar.
			w = max(w, warmupFor(o)+1)
		}
	}
	if s.Stop.Type == StopATR {
		w = max(w, s.Stop.Period+1)
	}
	if s.Target.Type == TargetATR {
		w = max(w, s.Target.Period+1)
	}
	return &Strategy{spec: s, hash: s.Hash(), id: s.ID(), warmup: w}, nil
}

// CompileJSON parses and compiles raw spec JSON.
func CompileJSON(raw []byte) (*Strategy, error) {
	s, err := Parse(raw)
	if err != nil {
		return nil, err
	}
	return Compile(s)
}

func (r *Strategy) ID() string         { return r.id }
func (r *Strategy) Name() string       { return r.spec.Name }
func (r *Strategy) Version() int       { return r.spec.Version }
func (r *Strategy) Params() any        { return r.spec }
func (r *Strategy) ParamsHash() string { return r.hash }
func (r *Strategy) WarmupBars() int    { return r.warmup }
func (r *Strategy) Spec() Spec         { return r.spec }
func (r *Strategy) Description() string {
	if r.spec.Description != "" {
		return "Rule strategy: " + r.spec.Description
	}
	return "Rule strategy: " + strings.Join(Describe(r.spec), " ")
}

// evaluator binds a spec to a frame.
type evaluator struct {
	s Spec
	f *frame
}

func (e *evaluator) value(o Operand, i int) float64 {
	if i < 0 || i >= len(e.f.bars) {
		return math.NaN()
	}
	if o.Value != nil {
		return *o.Value
	}
	v := e.f.get(featureKey{o.Feature, o.Period})[i]
	if o.Mult != 0 {
		v *= o.Mult
	}
	return v
}

func ok(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }

// holds evaluates a condition at bar i.
func (e *evaluator) holds(c Condition, i int) bool {
	l, r := e.value(c.Left, i), e.value(c.Right, i)
	if !ok(l) || !ok(r) {
		return false
	}
	switch c.Op {
	case OpGT:
		return l > r
	case OpGE:
		return l >= r
	case OpLT:
		return l < r
	case OpLE:
		return l <= r
	case OpCrossAbove, OpCrossBelow:
		pl, pr := e.value(c.Left, i-1), e.value(c.Right, i-1)
		if !ok(pl) || !ok(pr) {
			return false
		}
		if c.Op == OpCrossAbove {
			return l > r && pl <= pr
		}
		return l < r && pl >= pr
	}
	return false
}

func (e *evaluator) inWindow(i int) bool {
	m := e.f.minutesSinceOpen(i)
	minsToClose := e.f.sess.Close.Sub(e.f.bars[i].End()).Minutes()
	if minsToClose <= exitBeforeClose {
		return false
	}
	if w := e.s.Window; w != nil {
		return m >= float64(w.StartMinute) && m <= float64(w.EndMinute)
	}
	return m >= 0
}

func (e *evaluator) anyOK(i int) (bool, int) {
	n := 0
	for _, c := range e.s.Entry.Any {
		if e.holds(c, i) {
			n++
		}
	}
	return len(e.s.Entry.Any) == 0 || n > 0, n
}

// entryAt reports whether every entry rule passes at bar i.
func (e *evaluator) entryAt(i int) bool {
	price := e.f.bars[i].Close
	if !e.f.inSession(e.f.bars[i]) || !e.inWindow(i) || price < e.s.MinPrice {
		return false
	}
	for _, c := range e.s.Entry.All {
		if !e.holds(c, i) {
			return false
		}
	}
	if a, _ := e.anyOK(i); !a {
		return false
	}
	st := e.stopAt(i)
	return ok(st) && st > 0 && st < price
}

func (e *evaluator) stopAt(i int) float64 {
	price := e.f.bars[i].Close
	switch e.s.Stop.Type {
	case StopATR:
		atr := e.f.get(featureKey{FATR, e.s.Stop.Period})[i]
		if !ok(atr) || atr <= 0 {
			return math.NaN()
		}
		return price - e.s.Stop.Value*atr
	case StopPercent:
		return price * (1 - e.s.Stop.Value/100)
	case StopRangeLow:
		return e.f.get(featureKey{name: FORLow})[i]
	}
	return math.NaN()
}

func (e *evaluator) targetAt(i int, stop float64) float64 {
	price := e.f.bars[i].Close
	switch e.s.Target.Type {
	case TargetR:
		return price + e.s.Target.Value*(price-stop)
	case TargetATR:
		atr := e.f.get(featureKey{FATR, e.s.Target.Period})[i]
		if !ok(atr) || atr <= 0 {
			return math.NaN()
		}
		return price + e.s.Target.Value*atr
	case TargetPercent:
		return price * (1 + e.s.Target.Value/100)
	}
	return math.NaN()
}

func (e *evaluator) exitAt(i int) bool {
	for _, c := range e.s.Exit.Any {
		if e.holds(c, i) {
			return true
		}
	}
	return false
}

// position is the strategy's own view of whether it is in a trade today,
// replayed deterministically from today's earlier bars (stop, target, exit
// rules, max hold). The engine's real position may differ (for example when
// the risk engine refused the entry): then an exit signal is ignored and the
// next entry waits until this view is flat again.
type position struct {
	in            bool
	entryIdx      int
	stop, target  float64
	entriesToday  int
	lastExitIdx   int
	lastExitCause string
}

func (e *evaluator) held(p position, i int) float64 {
	return e.f.bars[i].End().Sub(e.f.bars[p.entryIdx].End()).Minutes()
}

// replay walks today's completed bars before last.
func (e *evaluator) replay(last int) position {
	p := position{lastExitIdx: -1}
	for j := e.f.todayStart; j < last; j++ {
		b := e.f.bars[j]
		if !e.f.inSession(b) {
			continue
		}
		if p.in {
			switch {
			case b.Low <= p.stop:
				p.in, p.lastExitIdx, p.lastExitCause = false, j, "stop"
			case b.High >= p.target:
				p.in, p.lastExitIdx, p.lastExitCause = false, j, "target"
			case e.exitAt(j):
				p.in, p.lastExitIdx, p.lastExitCause = false, j, "exit rule"
			case e.s.MaxHoldMinutes > 0 && e.held(p, j) >= float64(e.s.MaxHoldMinutes):
				p.in, p.lastExitIdx, p.lastExitCause = false, j, "max hold"
			}
			continue
		}
		if p.entriesToday < e.s.MaxEntriesPerDay && j != p.lastExitIdx && e.entryAt(j) {
			stop := e.stopAt(j)
			p = position{in: true, entryIdx: j, stop: stop, target: e.targetAt(j, stop), entriesToday: p.entriesToday + 1,
				lastExitIdx: p.lastExitIdx, lastExitCause: p.lastExitCause}
		}
	}
	return p
}

// Evaluate implements strategy.Strategy.
func (r *Strategy) Evaluate(in strategy.Input) strategy.Evaluation {
	s := r.spec
	ev := strategy.Evaluation{Symbol: in.Symbol, Action: strategy.ActionNone, Indicators: map[string]float64{},
		Entry: []strategy.Check{}, Exit: []strategy.Check{}}
	n := len(in.Bars)
	if n == 0 {
		ev.Note = "no bars"
		return ev
	}
	last := in.Bars[n-1]
	ev.BarStart, ev.Price = last.Start, last.Close
	if n < r.warmup {
		ev.Note = fmt.Sprintf("need %d bars of history, have %d", r.warmup, n)
		return ev
	}
	e := &evaluator{s: s, f: newFrame(in.Bars, in.Session, s.OpeningRangeMinutes)}
	L := n - 1
	price := last.Close
	inSession := e.f.inSession(last)

	// Indicators: every feature the spec uses, at the latest bar.
	for _, c := range s.conditions() {
		for _, o := range []Operand{c.Left, c.Right} {
			if o.Feature != "" {
				k := featureKey{o.Feature, o.Period}
				if v := e.f.get(k)[L]; ok(v) {
					ev.Indicators[k.label()] = round(v, 6)
				}
			}
		}
	}
	ev.Indicators["close"] = round(price, 6)

	add := func(list *[]strategy.Check, name string, pass bool, format string, a ...any) {
		*list = append(*list, strategy.Check{Name: name, Passed: pass, Detail: fmt.Sprintf(format, a...)})
	}
	pos := position{lastExitIdx: -1}
	if inSession {
		pos = e.replay(L)
	}
	minsSinceOpen := e.f.minutesSinceOpen(L)
	minsToClose := in.Session.Close.Sub(last.End()).Minutes()

	// Entry checks — all must pass.
	add(&ev.Entry, "in_session", inSession, "latest bar %s within today's regular session", last.Start.In(time.UTC).Format("15:04Z"))
	winDetail := fmt.Sprintf("%.0f min since open", minsSinceOpen)
	if w := s.Window; w != nil {
		winDetail += fmt.Sprintf(" (entries %d–%d)", w.StartMinute, w.EndMinute)
	}
	add(&ev.Entry, "entry_window", inSession && e.inWindow(L), "%s, %.0f min to close", winDetail, minsToClose)
	if s.MinPrice > 0 {
		add(&ev.Entry, "min_price", price >= s.MinPrice, "price %.2f ≥ %.2f", price, s.MinPrice)
	}
	add(&ev.Entry, "flat", !pos.in, "no open trade from this strategy today")
	add(&ev.Entry, "entries_today", pos.entriesToday < s.MaxEntriesPerDay, "%d of %d entries used today", pos.entriesToday, s.MaxEntriesPerDay)
	for i, c := range s.Entry.All {
		add(&ev.Entry, fmt.Sprintf("rule_%d", i+1), e.holds(c, L), "%s", e.detail(c, L))
	}
	if len(s.Entry.Any) > 0 {
		pass, k := e.anyOK(L)
		parts := make([]string, 0, len(s.Entry.Any))
		for _, c := range s.Entry.Any {
			mark := "✗"
			if e.holds(c, L) {
				mark = "✓"
			}
			parts = append(parts, mark+" "+e.detail(c, L))
		}
		add(&ev.Entry, "any_of", pass, "%d of %d: %s", k, len(s.Entry.Any), strings.Join(parts, "; "))
	}
	stop := e.stopAt(L)
	add(&ev.Entry, "valid_stop", ok(stop) && stop > 0 && stop < price, "stop %.4f below entry %.4f (%s)", stop, price, s.Stop.Type)

	// Exit checks — any one closes this strategy's trade.
	for i, c := range s.Exit.Any {
		add(&ev.Exit, fmt.Sprintf("exit_rule_%d", i+1), pos.in && e.holds(c, L), "%s", e.detail(c, L))
	}
	if s.MaxHoldMinutes > 0 {
		h := 0.0
		if pos.in {
			h = e.held(pos, L)
		}
		add(&ev.Exit, "max_hold", pos.in && h >= float64(s.MaxHoldMinutes), "held %.0f of %d min", h, s.MaxHoldMinutes)
	}
	add(&ev.Exit, "session_end", inSession && minsToClose <= exitBeforeClose, "%.0f min to close (flatten at ≤%d)", minsToClose, exitBeforeClose)

	switch {
	case allPassed(ev.Entry):
		target := e.targetAt(L, stop)
		if !ok(target) || target <= price {
			ev.Note = "target is not above the entry"
			return ev
		}
		ev.Action = strategy.ActionEnterLong
		ev.Stop, ev.Target = round(stop, 4), round(target, 4)
		ev.Score = 0.6
		if len(s.Entry.Any) > 0 {
			_, k := e.anyOK(L)
			ev.Score = round(0.5+0.5*float64(k)/float64(len(s.Entry.Any)), 4)
		}
	case pos.in && anyPassed(ev.Exit):
		ev.Action = strategy.ActionExitLong
	}
	return ev
}

func (e *evaluator) detail(c Condition, i int) string {
	l, r := e.value(c.Left, i), e.value(c.Right, i)
	return fmt.Sprintf("%s %s %s (%s vs %s)", operandLabel(c.Left), opWord(c.Op), operandLabel(c.Right), fmtNum(l), fmtNum(r))
}

func fmtNum(v float64) string {
	if !ok(v) {
		return "n/a"
	}
	return fmt.Sprintf("%.4g", v)
}

func allPassed(cs []strategy.Check) bool {
	for _, c := range cs {
		if !c.Passed {
			return false
		}
	}
	return true
}

func anyPassed(cs []strategy.Check) bool {
	for _, c := range cs {
		if c.Passed {
			return true
		}
	}
	return false
}

func round(v float64, places int) float64 {
	f := math.Pow(10, float64(places))
	return math.Round(v*f) / f
}

// MarshalJSON keeps json.Marshal(strategy) meaningful in logs.
func (r *Strategy) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{"id": r.id, "params_hash": r.hash, "spec": r.spec})
}

package rules

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

const validJSON = `{
  "version": 1,
  "name": "Trend pullback",
  "description": "Buy strength above VWAP",
  "entry": {
    "all": [
      {"left": {"feature": "close"}, "op": ">", "right": {"feature": "ema", "period": 3}},
      {"left": {"feature": "close"}, "op": ">", "right": {"feature": "vwap"}}
    ]
  },
  "window": {"start_minute": 15, "end_minute": 300},
  "stop": {"type": "percent", "value": 1},
  "target": {"type": "r_multiple", "value": 2},
  "max_hold_minutes": 10
}`

func mustParse(t *testing.T, s string) Spec {
	t.Helper()
	sp, err := Parse([]byte(s))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return sp
}

func TestParseCanonicalAndID(t *testing.T) {
	s := mustParse(t, validJSON)
	if s.OpeningRangeMinutes != DefaultORMinutes || s.MaxEntriesPerDay != 1 {
		t.Fatalf("defaults not filled: %+v", s)
	}
	id := s.ID()
	if !strings.HasPrefix(id, "rules-trend-pullback-") || len(id) > 40 || !IsRuleID(id) {
		t.Fatalf("id %q", id)
	}
	renamed := strings.Replace(validJSON, "Trend pullback", "Another name", 1)
	if mustParse(t, renamed).Hash() != s.Hash() {
		t.Fatal("hash should ignore the name")
	}
	changed := strings.Replace(validJSON, `"value": 2}`, `"value": 3}`, 1)
	if mustParse(t, changed).Hash() == s.Hash() {
		t.Fatal("hash should change with the logic")
	}
	// Round trip: canonical JSON parses to the same hash.
	again := mustParse(t, string(s.JSON()))
	if again.Hash() != s.Hash() {
		t.Fatal("canonical JSON round trip changed the hash")
	}
	st, err := Compile(s)
	if err != nil {
		t.Fatal(err)
	}
	if st.ID() != id || st.ParamsHash() != s.Hash() || st.WarmupBars() != 4 || st.Version() != 1 {
		t.Fatalf("compiled %s %s warmup %d", st.ID(), st.ParamsHash(), st.WarmupBars())
	}
	if slug("!!!", 20) != "spec" || slug("A very long strategy name indeed", 20) != "a-very-long-strategy" {
		t.Fatalf("slug %q %q", slug("!!!", 20), slug("A very long strategy name indeed", 20))
	}
}

func TestParseRejectsInvalid(t *testing.T) {
	var spec map[string]any
	if err := json.Unmarshal([]byte(validJSON), &spec); err != nil {
		t.Fatal(err)
	}
	cond := func(l, op, r string) string { return `{"left":` + l + `,"op":"` + op + `","right":` + r + `}` }
	withAll := func(cs ...string) string {
		return strings.Replace(validJSON, validEntryAll(), `"all": [`+strings.Join(cs, ",")+`]`, 1)
	}
	nine := make([]string, 9)
	for i := range nine {
		nine[i] = cond(`{"feature":"close"}`, ">", `{"value":1}`)
	}
	cases := map[string]string{
		"empty":            ``,
		"not json":         `{"version":`,
		"trailing":         validJSON + `{}`,
		"unknown field":    strings.Replace(validJSON, `"version": 1,`, `"version": 1, "code": "rm -rf /",`, 1),
		"bad version":      strings.Replace(validJSON, `"version": 1`, `"version": 2`, 1),
		"short name":       strings.Replace(validJSON, `"Trend pullback"`, `"ab"`, 1),
		"control in name":  strings.Replace(validJSON, `"Trend pullback"`, `"bad\u0007name"`, 1),
		"no entry":         withAll(),
		"too many":         withAll(nine...),
		"unknown feature":  withAll(cond(`{"feature":"eval"}`, ">", `{"value":1}`)),
		"bad op":           withAll(cond(`{"feature":"close"}`, "!=", `{"value":1}`)),
		"divide op":        withAll(cond(`{"feature":"close"}`, "/", `{"value":1}`)),
		"period missing":   withAll(cond(`{"feature":"ema"}`, ">", `{"value":1}`)),
		"period too big":   withAll(cond(`{"feature":"ema","period":201}`, ">", `{"value":1}`)),
		"period too small": withAll(cond(`{"feature":"rsi","period":1}`, ">", `{"value":1}`)),
		"period on vwap":   withAll(cond(`{"feature":"vwap","period":5}`, ">", `{"value":1}`)),
		"rvol period":      withAll(cond(`{"feature":"rvol","period":31}`, ">", `{"value":1}`)),
		"rsi constant":     withAll(cond(`{"feature":"rsi","period":14}`, ">", `{"value":150}`)),
		"left constant":    withAll(cond(`{"value":1}`, "<", `{"feature":"close"}`)),
		"both kinds":       withAll(cond(`{"feature":"close","value":3}`, ">", `{"value":1}`)),
		"empty operand":    withAll(cond(`{"feature":"close"}`, ">", `{}`)),
		"same operand":     withAll(cond(`{"feature":"close"}`, ">", `{"feature":"close"}`)),
		"units":            withAll(cond(`{"feature":"close"}`, ">", `{"feature":"rsi","period":14}`)),
		"mult on value":    withAll(cond(`{"feature":"close"}`, ">", `{"value":1,"mult":2}`)),
		"huge mult":        withAll(cond(`{"feature":"close"}`, ">", `{"feature":"vwap","mult":500}`)),
		"bad stop type":    strings.Replace(validJSON, `"type": "percent", "value": 1`, `"type": "trailing", "value": 1`, 1),
		"huge stop":        strings.Replace(validJSON, `"type": "percent", "value": 1`, `"type": "percent", "value": 90`, 1),
		"range stop value": strings.Replace(validJSON, `"type": "percent", "value": 1`, `"type": "range_low", "value": 1`, 1),
		"bad target":       strings.Replace(validJSON, `"type": "r_multiple", "value": 2`, `"type": "r_multiple", "value": 100`, 1),
		"window inverted":  strings.Replace(validJSON, `"start_minute": 15, "end_minute": 300`, `"start_minute": 300, "end_minute": 15`, 1),
		"window too long":  strings.Replace(validJSON, `"end_minute": 300`, `"end_minute": 500`, 1),
		"hold too short":   strings.Replace(validJSON, `"max_hold_minutes": 10`, `"max_hold_minutes": 2`, 1),
		"one any":          strings.Replace(validJSON, `"entry": {`, `"entry": {"any": [`+cond(`{"feature":"close"}`, ">", `{"value":1}`)+`],`, 1),
		"string number":    strings.Replace(validJSON, `"max_hold_minutes": 10`, `"max_hold_minutes": "10"`, 1),
		"entries per day":  strings.Replace(validJSON, `"max_hold_minutes": 10`, `"max_hold_minutes": 10, "max_entries_per_day": 50`, 1),
		"oversized":        strings.Replace(validJSON, `"Buy strength above VWAP"`, `"`+strings.Repeat("x", MaxSpecBytes)+`"`, 1),
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(raw)); err == nil {
				t.Fatalf("accepted invalid spec:\n%s", raw)
			}
		})
	}
	if _, err := Compile(Spec{}); err == nil {
		t.Fatal("compiled an empty spec")
	}
}

func validEntryAll() string {
	i := strings.Index(validJSON, `"all": [`)
	j := strings.Index(validJSON[i:], "]\n  }")
	return validJSON[i : i+j+1]
}

// TestParseRandomMutationsNeverPanic mutates a valid spec at random: every
// result is either rejected or compiles and evaluates without panicking.
func TestParseRandomMutationsNeverPanic(t *testing.T) {
	rng := rand.New(rand.NewPCG(7, 11))
	bars, sess := dayBars(60, func(i int) float64 { return 50 + math.Sin(float64(i)/4) })
	tokens := []string{`"`, `{`, `}`, `[`, `]`, `,`, `:`, `0`, `-1`, `1e400`, `null`, `true`, `"ema"`, `"period"`, `999`, `"crosses_above"`}
	for n := 0; n < 3000; n++ {
		b := []byte(validJSON)
		for k := 0; k < 1+rng.IntN(3); k++ {
			pos := rng.IntN(len(b))
			switch rng.IntN(3) {
			case 0:
				b = append(b[:pos], b[min(len(b), pos+1+rng.IntN(5)):]...)
			case 1:
				tok := tokens[rng.IntN(len(tokens))]
				b = append(b[:pos], append([]byte(tok), b[pos:]...)...)
			default:
				b[pos] = byte(32 + rng.IntN(95))
			}
		}
		s, err := Parse(b)
		if err != nil {
			continue
		}
		st, err := Compile(s)
		if err != nil {
			t.Fatalf("parsed spec failed to compile: %v\n%s", err, b)
		}
		_ = st.Evaluate(strategy.Input{Symbol: "AAA", Bars: bars, Session: sess})
		_ = Describe(s)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte(validJSON))
	f.Add([]byte(`{"version":1}`))
	bars, sess := dayBars(30, func(i int) float64 { return 20 + float64(i%7) })
	f.Fuzz(func(t *testing.T, b []byte) {
		s, err := Parse(b)
		if err != nil {
			return
		}
		st, err := Compile(s)
		if err != nil {
			t.Fatal(err)
		}
		st.Evaluate(strategy.Input{Symbol: "AAA", Bars: bars, Session: sess})
	})
}

// dayBars builds one prior session (flat at 50) and n bars of today with
// closes from price(i). Volume is constant.
func dayBars(n int, price func(i int) float64) ([]market.Bar, market.Session) {
	prevOpen := time.Date(2026, 11, 30, 14, 30, 0, 0, time.UTC)
	open := time.Date(2026, 12, 1, 14, 30, 0, 0, time.UTC)
	var bars []market.Bar
	for k := 0; k < 78; k++ {
		st := prevOpen.Add(time.Duration(k) * 5 * time.Minute)
		bars = append(bars, market.Bar{Symbol: "AAA", Timeframe: "5Min", Start: st, Open: 50, High: 50.5, Low: 49.5, Close: 50, Volume: 1000, VWAP: 50})
	}
	prev := 50.0
	for i := 0; i < n; i++ {
		c := price(i)
		bars = append(bars, market.Bar{Symbol: "AAA", Timeframe: "5Min", Start: open.Add(time.Duration(i) * 5 * time.Minute),
			Open: prev, High: math.Max(prev, c) + 0.05, Low: math.Min(prev, c) - 0.05, Close: c, Volume: 1000, VWAP: (prev + c) / 2})
		prev = c
	}
	return bars, market.Session{Date: "2026-12-01", Open: open, Close: open.Add(390 * time.Minute)}
}

func evalAt(st strategy.Strategy, bars []market.Bar, sess market.Session, upto int) strategy.Evaluation {
	return st.Evaluate(strategy.Input{Symbol: "AAA", Bars: bars[:upto], Session: sess})
}

func TestEvaluateEntryHoldAndExit(t *testing.T) {
	st, err := CompileJSON([]byte(validJSON))
	if err != nil {
		t.Fatal(err)
	}
	bars, sess := dayBars(20, func(i int) float64 { return 50 + 0.2*float64(i+1) }) // steady rise
	prevN := 78
	// Bar index 2 of today ends 15 min after the open: the window opens.
	ev := evalAt(st, bars, sess, prevN+2)
	if ev.Action != strategy.ActionNone {
		t.Fatalf("entered before the window: %+v", ev.Entry)
	}
	ev = evalAt(st, bars, sess, prevN+3)
	if ev.Action != strategy.ActionEnterLong {
		t.Fatalf("expected entry, got %s %+v", ev.Action, ev.Entry)
	}
	price := bars[prevN+2].Close
	if math.Abs(ev.Stop-round(price*0.99, 4)) > 1e-9 || math.Abs(ev.Target-round(price+2*(price-price*0.99), 4)) > 1e-6 {
		t.Fatalf("stop %v target %v for price %v", ev.Stop, ev.Target, price)
	}
	if ev.Indicators["ema_3"] == 0 || ev.Indicators["vwap"] == 0 {
		t.Fatalf("indicators %v", ev.Indicators)
	}
	// Next bar: already in a trade (virtually), so no second entry.
	ev = evalAt(st, bars, sess, prevN+4)
	if ev.Action == strategy.ActionEnterLong {
		t.Fatal("entered twice")
	}
	// 10 minutes after the entry bar: max hold triggers the exit.
	ev = evalAt(st, bars, sess, prevN+5)
	if ev.Action != strategy.ActionExitLong {
		t.Fatalf("expected max-hold exit, got %s %+v", ev.Action, ev.Exit)
	}
	// After the exit, one entry per day is used up.
	for k := prevN + 6; k <= len(bars); k++ {
		if evalAt(st, bars, sess, k).Action == strategy.ActionEnterLong {
			t.Fatalf("re-entered at %d despite max_entries_per_day=1", k)
		}
	}
	// Deterministic.
	a, b := evalAt(st, bars, sess, prevN+3), evalAt(st, bars, sess, prevN+3)
	if a.Action != b.Action || a.Stop != b.Stop || a.Score != b.Score {
		t.Fatal("not deterministic")
	}
	// Warm-up.
	if ev := evalAt(st, bars, sess, 2); ev.Note == "" || ev.Action != strategy.ActionNone {
		t.Fatalf("warm-up not reported: %+v", ev)
	}
}

func TestEvaluateStopReplayAllowsSecondEntry(t *testing.T) {
	raw := strings.Replace(validJSON, `"max_hold_minutes": 10`, `"max_entries_per_day": 2`, 1)
	st, err := CompileJSON([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	// Rise, crash through the 1% stop, then rise again.
	path := []float64{50.2, 50.4, 50.6, 50.8, 49.0, 48.0, 48.5, 49.5, 50.5, 51.5, 52.5, 53.5}
	bars, sess := dayBars(len(path), func(i int) float64 { return path[i] })
	entries := 0
	for k := 79; k <= len(bars); k++ {
		if evalAt(st, bars, sess, k).Action == strategy.ActionEnterLong {
			entries++
		}
	}
	if entries != 2 {
		t.Fatalf("expected 2 entries (stopped out, then a second), got %d", entries)
	}
}

func TestFeatures(t *testing.T) {
	bars, sess := dayBars(10, func(i int) float64 { return 51 + float64(i) })
	f := newFrame(bars, sess, 15)
	if f.todayStart != 78 || f.prevClose != 50 || f.prevHigh != 50.5 || f.prevLow != 49.5 {
		t.Fatalf("frame %d %v %v %v", f.todayStart, f.prevClose, f.prevHigh, f.prevLow)
	}
	orh := f.get(featureKey{name: FORHigh})
	if !math.IsNaN(orh[78+2]) || math.IsNaN(orh[78+3]) || orh[78+3] != bars[78+2].High {
		t.Fatalf("opening range %v %v", orh[78+2], orh[78+3])
	}
	gap := f.get(featureKey{name: FGapPct})
	if math.Abs(gap[80]-0) > 1e-9 { // today's first open is the prior close (50)
		t.Fatalf("gap %v", gap[80])
	}
	if m := f.get(featureKey{name: FMinutes}); m[78] != 5 || !math.IsNaN(m[0]) {
		t.Fatalf("minutes %v %v", m[78], m[0])
	}
	dh := f.get(featureKey{name: FDayHigh})
	if !math.IsNaN(dh[78]) || dh[79] != bars[78].High {
		t.Fatalf("day high %v %v", dh[78], dh[79])
	}
	if s := sma([]float64{1, 2, 3, 4}, 2); !math.IsNaN(s[0]) || s[1] != 1.5 || s[3] != 3.5 {
		t.Fatalf("sma %v", s)
	}
	roc := f.get(featureKey{FROC, 2})
	if math.Abs(roc[80]-(bars[80].Close/bars[78].Close-1)*100) > 1e-9 {
		t.Fatalf("roc %v", roc[80])
	}
}

func TestCrossesAndDescribe(t *testing.T) {
	raw := `{"version":1,"name":"VWAP reclaim","entry":{"all":[{"left":{"feature":"close"},"op":"crosses_above","right":{"feature":"vwap"}}],
	"any":[{"left":{"feature":"rvol","period":5},"op":">=","right":{"value":1.5}},{"left":{"feature":"rsi","period":14},"op":"<","right":{"value":60}}]},
	"stop":{"type":"atr","value":1.5},"target":{"type":"atr","value":3},"exit":{"any":[{"left":{"feature":"close"},"op":"<","right":{"feature":"vwap","mult":0.99}}]},
	"min_price":5}`
	s := mustParse(t, raw)
	if s.Stop.Period != DefaultATRPeriod || s.Target.Period != DefaultATRPeriod {
		t.Fatal("ATR periods not defaulted")
	}
	lines := strings.Join(Describe(s), "\n")
	for _, want := range []string{"the price crosses above VWAP", "relative volume (vs 5 sessions) is at or above 1.5", "1.5 × ATR(14) below",
		"3 × ATR(14) above", "Sell early if any of: the price is below 0.99 × VWAP", "at least $5"} {
		if !strings.Contains(lines, want) {
			t.Errorf("description lacks %q:\n%s", want, lines)
		}
	}
	st, err := Compile(s)
	if err != nil {
		t.Fatal(err)
	}
	// Dip below VWAP then reclaim it.
	path := []float64{49.5, 49.0, 48.8, 48.9, 49.4, 50.6, 50.8}
	bars, sess := dayBars(len(path), func(i int) float64 { return path[i] })
	e := &evaluator{s: st.spec, f: newFrame(bars, sess, 15)}
	crossed := -1
	for i := 79; i < len(bars); i++ {
		if e.holds(s.Entry.All[0], i) {
			crossed = i
			break
		}
	}
	if crossed < 0 {
		t.Fatal("no VWAP cross found")
	}
	if g := SchemaJSON(); !json.Valid(g) || !strings.Contains(Guide(), "or_high") {
		t.Fatal("schema/guide")
	}
}

package strategy

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// series builds `days` quiet prior sessions (78 flat-ish bars, volume 1000)
// followed by `today` bars on the final session produced by gen(i).
func series(days, today int, gen func(i int) (close float64, vol int64)) ([]market.Bar, market.Session) {
	var bars []market.Bar
	start := time.Date(2026, 11, 30, 14, 30, 0, 0, time.UTC) // Mon, EST
	for d := range days {
		open := start.AddDate(0, 0, d)
		for i := range 78 {
			c := 100 + 0.05*float64(i%2)
			bars = append(bars, market.Bar{Symbol: "TEST", Timeframe: "5Min", Start: open.Add(time.Duration(i) * 5 * time.Minute),
				Open: c, High: c + 0.1, Low: c - 0.1, Close: c, Volume: 1000, VWAP: c})
		}
	}
	open := start.AddDate(0, 0, days)
	sess := market.Session{Date: market.ExchangeDate(open), Open: open, Close: open.Add(390 * time.Minute)}
	prev := 100.0
	for i := range today {
		c, v := gen(i)
		hi, lo := max(c, prev)+0.05, min(c, prev)-0.05
		bars = append(bars, market.Bar{Symbol: "TEST", Timeframe: "5Min", Start: open.Add(time.Duration(i) * 5 * time.Minute),
			Open: prev, High: hi, Low: lo, Close: c, Volume: v, VWAP: (hi + lo + c) / 3})
		prev = c
	}
	return bars, sess
}

func check(t *testing.T, ev Evaluation, name string) Check {
	t.Helper()
	for _, c := range append(append([]Check{}, ev.Entry...), ev.Exit...) {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("check %s missing", name)
	return Check{}
}

func newDefault(t *testing.T) *Momentum {
	t.Helper()
	m, err := NewMomentum(DefaultMomentumParams())
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A gentle, choppy uptrend: mostly up with small pullbacks so RSI stays
// below 70, on volume three times the usual.
func choppyUp(i int) (float64, int64) {
	steps := []float64{0.2, -0.1, 0.15, -0.08}
	c := 100.0
	for j := 0; j <= i; j++ {
		c += steps[j%len(steps)]
	}
	return c, 3000
}

func TestMomentumEntersOnRisingHighVolumeTrend(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(10, 12, choppyUp)
	ev := m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess, Now: bars[len(bars)-1].End()})
	if ev.Action != ActionEnterLong {
		js, _ := json.MarshalIndent(ev, "", " ")
		t.Fatalf("want ENTER_LONG, got %s", js)
	}
	if !(ev.Stop < ev.Price && ev.Target > ev.Price && ev.Score > 0 && ev.Score <= 1) {
		t.Errorf("stop/target/score wrong: %+v", ev)
	}
	if rv := ev.Indicators["relative_volume"]; rv < 2.9 || rv > 3.1 {
		t.Errorf("relative volume %v", rv)
	}
}

func TestMomentumNoEntryInOpeningMinutes(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(10, 2, choppyUp) // only 10 minutes into the session
	ev := m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess})
	if ev.Action == ActionEnterLong || check(t, ev, "entry_window").Passed {
		t.Errorf("entered inside the no-entry window: %+v", ev.Entry)
	}
}

func TestMomentumNeedsRelativeVolume(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(10, 12, func(i int) (float64, int64) { c, _ := choppyUp(i); return c, 1000 })
	ev := m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess})
	if ev.Action == ActionEnterLong || check(t, ev, "relative_volume").Passed {
		t.Errorf("entered without volume: %+v", ev)
	}
}

func TestMomentumExitsOnBreakdown(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(10, 20, func(i int) (float64, int64) {
		if i < 12 {
			return choppyUp(i)
		}
		c, _ := choppyUp(11)
		return c - 0.3*float64(i-11), 3000
	})
	ev := m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess})
	if ev.Action != ActionExitLong || !check(t, ev, "below_ema_fast").Passed {
		t.Errorf("want EXIT_LONG, got %s %+v", ev.Action, ev.Exit)
	}
}

func TestMomentumWarmup(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(0, 5, choppyUp)
	ev := m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess})
	if ev.Action != ActionNone || ev.Note == "" {
		t.Errorf("%+v", ev)
	}
}

func TestMomentumIsDeterministic(t *testing.T) {
	m := newDefault(t)
	bars, sess := series(10, 12, choppyUp)
	a, _ := json.Marshal(m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess}))
	b, _ := json.Marshal(m.Evaluate(Input{Symbol: "TEST", Bars: bars, Session: sess}))
	if string(a) != string(b) {
		t.Error("evaluation not deterministic")
	}
}

func TestParamsJSONRoundTripAndValidation(t *testing.T) {
	stored := ParamsToJSON(DefaultMomentumParams())
	stored["rsi_min"] = json.RawMessage(`55`)
	p, err := MomentumParamsFromJSON(stored)
	if err != nil || p.RSIMin != 55 || p.EMAFast != 9 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := MomentumParamsFromJSON(map[string]json.RawMessage{"bogus": json.RawMessage(`1`)}); err == nil {
		t.Error("unknown key accepted")
	}
	if _, err := MomentumParamsFromJSON(map[string]json.RawMessage{"ema_fast": json.RawMessage(`30`)}); err == nil {
		t.Error("ema_fast >= ema_slow accepted")
	}
	m1, _ := NewMomentum(DefaultMomentumParams())
	m2, _ := NewMomentum(p)
	if m1.ParamsHash() == m2.ParamsHash() {
		t.Error("params hash should change with params")
	}
}

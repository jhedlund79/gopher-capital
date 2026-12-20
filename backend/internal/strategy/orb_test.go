package strategy

import (
	"encoding/json"
	"math"
	"reflect"
	"testing"
)

// orbDay builds two quiet prior sessions plus today's bars from closes and
// volumes (volume 1000 where vols is shorter). The opening range of the
// first three 5-minute bars is high 100.25 / low 99.85 with the default
// series generator.
func orbDay(closes []float64, vols map[int]int64) (Input, int) {
	bars, sess := series(2, len(closes), func(i int) (float64, int64) {
		v := int64(1000)
		if x, ok := vols[i]; ok {
			v = x
		}
		return closes[i], v
	})
	return Input{Symbol: "TEST", Bars: bars, Session: sess, Now: sess.Open}, len(bars)
}

func newORB(t *testing.T, mut func(*ORBParams)) *ORB {
	t.Helper()
	p := DefaultORBParams()
	if mut != nil {
		mut(&p)
	}
	o, err := NewORB(p)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// flat extends closes to n bars by repeating the last close.
func flat(closes []float64, n int) []float64 {
	for len(closes) < n {
		closes = append(closes, closes[len(closes)-1])
	}
	return closes
}

var rangeBars = []float64{100.2, 99.9, 100.1}

func TestORBEntersOnFirstBreakoutWithVolume(t *testing.T) {
	in, _ := orbDay(append(append([]float64{}, rangeBars...), 100.2, 100.6), map[int]int64{4: 3000})
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action != ActionEnterLong {
		t.Fatalf("action %s, checks %+v", ev.Action, ev.Entry)
	}
	if ev.Indicators["range_high"] != 100.25 || ev.Indicators["range_low"] != 99.85 {
		t.Errorf("range %v", ev.Indicators)
	}
	if ev.Stop != 99.85 {
		t.Errorf("stop %v, want range low 99.85", ev.Stop)
	}
	if want := 100.6 + 2*(100.6-99.85); math.Abs(ev.Target-want) > 1e-9 {
		t.Errorf("target %v, want %v", ev.Target, want)
	}
	if ev.Score <= 0 || ev.Score > 1 {
		t.Errorf("score %v", ev.Score)
	}
	if ev.Indicators["volume_ratio"] != 3 {
		t.Errorf("volume ratio %v", ev.Indicators["volume_ratio"])
	}
}

func TestORBRequiresVolumeWhenConfigured(t *testing.T) {
	in, _ := orbDay(append(append([]float64{}, rangeBars...), 100.2, 100.6), nil)
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action != ActionNone || check(t, ev, "volume_confirm").Passed {
		t.Fatalf("entered without volume: %s %+v", ev.Action, ev.Entry)
	}
	ev = newORB(t, func(p *ORBParams) { p.VolumeConfirm = false }).Evaluate(in)
	if ev.Action != ActionEnterLong {
		t.Fatalf("volume confirmation off: %s %+v", ev.Action, ev.Entry)
	}
}

func TestORBOnlyFirstBreakout(t *testing.T) {
	in, _ := orbDay(append(append([]float64{}, rangeBars...), 100.6, 100.9), map[int]int64{3: 3000, 4: 3000})
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action == ActionEnterLong || check(t, ev, "first_breakout").Passed {
		t.Fatalf("second close above the level entered: %+v", ev.Entry)
	}
}

func TestORBWaitsForRangeToComplete(t *testing.T) {
	in, _ := orbDay([]float64{100.2, 101}, map[int]int64{1: 5000})
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action != ActionNone || check(t, ev, "range_complete").Passed {
		t.Fatalf("entered inside the opening range: %+v", ev.Entry)
	}
}

func TestORBNoEntryAfterCutoff(t *testing.T) {
	closes := flat(append([]float64{}, rangeBars...), 30) // 30 bars = 150 min
	closes = append(closes, 100.6)
	in, _ := orbDay(closes, map[int]int64{30: 3000})
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action == ActionEnterLong || check(t, ev, "entry_cutoff").Passed {
		t.Fatalf("entered after the cutoff: %+v", ev.Entry)
	}
	ev = newORB(t, func(p *ORBParams) { p.EntryCutoffMinutes = 180 }).Evaluate(in)
	if ev.Action != ActionEnterLong {
		t.Fatalf("later cutoff should allow it: %+v", ev.Entry)
	}
}

func TestORBRejectsWideRange(t *testing.T) {
	in, _ := orbDay(append(append([]float64{}, rangeBars...), 100.2, 100.6), map[int]int64{4: 3000})
	ev := newORB(t, func(p *ORBParams) { p.MaxRangePct = 0.002 }).Evaluate(in) // range is 0.4%
	if ev.Action == ActionEnterLong || check(t, ev, "range_width").Passed {
		t.Fatalf("wide range entered: %+v", ev.Entry)
	}
}

func TestORBATRStopAndBuffer(t *testing.T) {
	in, _ := orbDay(append(append([]float64{}, rangeBars...), 100.2, 100.6), map[int]int64{4: 3000})
	ev := newORB(t, func(p *ORBParams) { p.StopMode = ORBStopATR; p.StopATR = 1; p.TargetR = 3 }).Evaluate(in)
	if ev.Action != ActionEnterLong {
		t.Fatalf("%+v", ev.Entry)
	}
	atr := ev.Indicators["atr"]
	if math.Abs(ev.Stop-round(100.6-atr, 4)) > 1e-4 || math.Abs(ev.Target-(100.6+3*atr)) > 1e-3 {
		t.Errorf("stop %v target %v atr %v", ev.Stop, ev.Target, atr)
	}
	// A 0.5% buffer puts the level above the breakout close.
	ev = newORB(t, func(p *ORBParams) { p.BreakoutBufferPct = 0.005 }).Evaluate(in)
	if ev.Action == ActionEnterLong || check(t, ev, "breakout").Passed {
		t.Fatalf("buffer ignored: %+v", ev.Entry)
	}
}

func TestORBExitsBeforeTheClose(t *testing.T) {
	in, _ := orbDay(flat(append([]float64{}, rangeBars...), 78), nil)
	ev := newORB(t, nil).Evaluate(in)
	if ev.Action != ActionExitLong || !check(t, ev, "session_end").Passed {
		t.Fatalf("no end-of-day exit: %s %+v", ev.Action, ev.Exit)
	}
	in, _ = orbDay(flat(append([]float64{}, rangeBars...), 40), nil)
	if ev := newORB(t, nil).Evaluate(in); ev.Action != ActionNone {
		t.Fatalf("mid-session action %s", ev.Action)
	}
}

func TestORBDeterministicAndWarmup(t *testing.T) {
	in, n := orbDay(append(append([]float64{}, rangeBars...), 100.2, 100.6), map[int]int64{4: 3000})
	o := newORB(t, nil)
	a, b := o.Evaluate(in), o.Evaluate(in)
	if !reflect.DeepEqual(a, b) {
		t.Fatal("same bars, different evaluations")
	}
	if newORB(t, nil).ParamsHash() != o.ParamsHash() {
		t.Fatal("params hash not stable")
	}
	in.Bars = in.Bars[n-5:]
	if ev := o.Evaluate(in); ev.Note == "" || ev.Action != ActionNone {
		t.Fatalf("warm-up not enforced: %+v", ev)
	}
	if ev := o.Evaluate(Input{Symbol: "X"}); ev.Note != "no bars" {
		t.Fatalf("empty input: %+v", ev)
	}
}

func TestORBParams(t *testing.T) {
	p, err := ORBParamsFromJSON(map[string]json.RawMessage{"range_minutes": json.RawMessage(`30`), "stop_mode": json.RawMessage(`"atr"`)})
	if err != nil || p.RangeMinutes != 30 || p.StopMode != ORBStopATR || p.TargetR != 2 {
		t.Fatalf("%+v %v", p, err)
	}
	if _, err := ORBParamsFromJSON(map[string]json.RawMessage{"nope": json.RawMessage(`1`)}); err == nil {
		t.Error("unknown key accepted")
	}
	for name, mut := range map[string]func(*ORBParams){
		"range":  func(p *ORBParams) { p.RangeMinutes = 0 },
		"cutoff": func(p *ORBParams) { p.EntryCutoffMinutes = p.RangeMinutes },
		"mode":   func(p *ORBParams) { p.StopMode = "trailing" },
		"target": func(p *ORBParams) { p.TargetR = 0 },
		"buffer": func(p *ORBParams) { p.BreakoutBufferPct = -0.1 },
	} {
		p := DefaultORBParams()
		mut(&p)
		if _, err := NewORB(p); err == nil {
			t.Errorf("%s: invalid params accepted", name)
		}
	}
}

func TestIDFromSignalUID(t *testing.T) {
	if got := IDFromSignalUID("orb|v1|abc|AAPL|5Min|2026-12-18T15:00:00Z|ENTER_LONG"); got != ORBID {
		t.Errorf("%q", got)
	}
	if got := IDFromSignalUID("u1"); got != "" {
		t.Errorf("%q", got)
	}
}

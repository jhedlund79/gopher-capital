package indicators

import (
	"math"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestEMA(t *testing.T) {
	got := EMA([]float64{1, 2, 3, 4, 5}, 3)
	if !math.IsNaN(got[0]) || !math.IsNaN(got[1]) || !near(got[2], 2) || !near(got[3], 3) || !near(got[4], 4) {
		t.Errorf("EMA = %v", got)
	}
	if v := EMA([]float64{1, 2}, 3); !math.IsNaN(v[1]) {
		t.Error("short input should be all NaN")
	}
}

func TestRSI(t *testing.T) {
	up := []float64{1, 2, 3, 4, 5, 6}
	if r := RSI(up, 3); !math.IsNaN(r[2]) || r[3] != 100 || r[5] != 100 {
		t.Errorf("all-up RSI = %v", r)
	}
	down := []float64{6, 5, 4, 3, 2, 1}
	if r := RSI(down, 3); r[5] != 0 {
		t.Errorf("all-down RSI = %v", r)
	}
	alt := []float64{10, 11, 10, 11, 10, 11, 10}
	// gains and losses of 1 alternate; first window (3 changes) = 2 up / 1 down.
	r := RSI(alt, 3)
	if !near(r[3], 100-100/(1+2.0)) {
		t.Errorf("RSI[3] = %v", r[3])
	}
	// Wilder smoothing then pulls toward 50 as the pattern continues.
	if !(r[6] > 30 && r[6] < 70) {
		t.Errorf("RSI[6] = %v", r[6])
	}
	if r := RSI([]float64{5, 5, 5, 5}, 3); r[3] != 50 {
		t.Errorf("flat RSI = %v", r[3])
	}
}

func bar(start time.Time, o, h, l, c float64, v int64) market.Bar {
	return market.Bar{Symbol: "X", Timeframe: "5Min", Start: start, Open: o, High: h, Low: l, Close: c, Volume: v}
}

var t0 = time.Date(2026, 12, 14, 14, 30, 0, 0, time.UTC) // Mon 09:30 ET

func TestTrueRangeAndATR(t *testing.T) {
	bs := []market.Bar{
		bar(t0, 10, 11, 9, 10, 1),                     // TR 2
		bar(t0.Add(5*time.Minute), 10, 13, 10, 12, 1), // TR max(3, 3, 0) = 3
		bar(t0.Add(10*time.Minute), 12, 12, 8, 9, 1),  // TR max(4, 0, 4) = 4
		bar(t0.Add(15*time.Minute), 9, 10, 9, 10, 1),  // TR max(1, 1, 0) = 1
	}
	tr := TrueRange(bs)
	want := []float64{2, 3, 4, 1}
	for i := range want {
		if !near(tr[i], want[i]) {
			t.Fatalf("TR = %v", tr)
		}
	}
	atr := ATR(bs, 3)
	if !math.IsNaN(atr[1]) || !near(atr[2], 3) || !near(atr[3], (3*2+1)/3.0) {
		t.Errorf("ATR = %v", atr)
	}
}

func TestVWAPResetsEachSession(t *testing.T) {
	bs := []market.Bar{
		bar(t0, 10, 10, 10, 10, 100),
		bar(t0.Add(5*time.Minute), 20, 20, 20, 20, 300),
		bar(t0.Add(24*time.Hour), 50, 50, 50, 50, 10),
	}
	bs[1].VWAP = 21 // bar's own VWAP wins over typical price
	v := VWAP(bs)
	if !near(v[0], 10) || !near(v[1], (10*100+21*300)/400.0) || !near(v[2], 50) {
		t.Errorf("VWAP = %v", v)
	}
}

func TestROC(t *testing.T) {
	r := ROC([]float64{100, 110, 121}, 1)
	if !math.IsNaN(r[0]) || !near(r[1], 0.1) || !near(r[2], 0.1) {
		t.Errorf("ROC = %v", r)
	}
}

func TestRelativeVolumeUsesSameTimeOfDay(t *testing.T) {
	var bs []market.Bar
	// Three sessions, two bars each: 09:30 busy, 09:35 quiet.
	for d, vols := range [][2]int64{{1000, 100}, {3000, 300}, {4000, 100}} {
		day := t0.AddDate(0, 0, d)
		bs = append(bs, bar(day, 1, 1, 1, 1, vols[0]), bar(day.Add(5*time.Minute), 1, 1, 1, 1, vols[1]))
	}
	rv := RelativeVolume(bs, 10)
	if !math.IsNaN(rv[0]) || !math.IsNaN(rv[1]) {
		t.Error("first session has no history")
	}
	if !near(rv[2], 3) || !near(rv[3], 3) { // vs day 1
		t.Errorf("day 2 = %v %v", rv[2], rv[3])
	}
	if !near(rv[4], 2) || !near(rv[5], 0.5) { // vs avg(day1, day2) = 2000 / 200
		t.Errorf("day 3 = %v %v", rv[4], rv[5])
	}
	if rv := RelativeVolume(bs, 1); !near(rv[4], 4000.0/3000) {
		t.Errorf("lookback 1 = %v", rv[4])
	}
}

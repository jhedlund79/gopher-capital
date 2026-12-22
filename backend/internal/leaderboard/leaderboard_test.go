package leaderboard

import (
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// 2026-03-02 is a Monday; 14:30 UTC = 09:30 ET.
var open = time.Date(2026, 3, 2, 14, 30, 0, 0, time.UTC)

func bar(min int, o, h, l, c float64) market.Bar {
	return market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: open.Add(time.Duration(min) * time.Minute), Open: o, High: h, Low: l, Close: c}
}

func TestReplay(t *testing.T) {
	sig := SignalInfo{UID: "s", Symbol: "AAPL", Timeframe: "5Min", BarStart: open, Price: 100, Stop: 98, Target: 104}
	later := open.Add(48 * time.Hour)
	cases := []struct {
		name string
		bars []market.Bar
		now  time.Time
		want Outcome
	}{
		{"target", []market.Bar{bar(0, 99, 100, 99, 100), bar(5, 100, 101, 99.5, 101), bar(10, 101, 104.5, 100, 104)}, later,
			Outcome{Known: true, Win: true, ReturnPct: 4, Source: "replay", Exit: "target"}},
		{"stop first in same bar", []market.Bar{bar(5, 100, 105, 97, 101)}, later,
			Outcome{Known: true, Win: false, ReturnPct: -2, Source: "replay", Exit: "stop"}},
		{"gap below stop fills at open", []market.Bar{bar(5, 96, 97, 95, 96)}, later,
			Outcome{Known: true, Win: false, ReturnPct: -4, Source: "replay", Exit: "stop"}},
		{"end of day close", []market.Bar{bar(5, 100, 101, 99, 100.5), bar(10, 100.5, 102, 100, 101), bar(24*60, 101, 110, 101, 109)}, later,
			Outcome{Known: true, Win: true, ReturnPct: 1, Source: "replay", Exit: "close"}},
		{"day still running", []market.Bar{bar(5, 100, 101, 99, 100.5)}, open.Add(time.Hour), Pending},
		{"no later bars", []market.Bar{bar(0, 99, 100, 99, 100)}, later, Pending},
	}
	for _, c := range cases {
		if got := Replay(sig, c.bars, c.now); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
	daily := SignalInfo{Timeframe: "1Day", BarStart: open, Price: 100}
	if got := Replay(daily, []market.Bar{{Start: open.Add(24 * time.Hour), Open: 100, High: 101, Low: 99, Close: 99}}, later); !got.Known || got.Win {
		t.Errorf("daily: %+v", got)
	}
}

func TestTradeOutcome(t *testing.T) {
	o := TradeOutcome(-250, 10_000)
	if !o.Known || o.Win || o.ReturnPct != -2.5 || o.Source != "trade" {
		t.Fatalf("%+v", o)
	}
}

func TestScore(t *testing.T) {
	at := open
	v := func(model string, shadow bool, uid, action string, conf float64, lat int64) Verdict {
		return Verdict{Model: model, Shadow: shadow, SignalUID: uid, Symbol: "AAPL", Valid: action != "", Action: action, Confidence: conf, LatencyMs: lat, CreatedAt: at}
	}
	in := Input{
		Now: at, Since: at.Add(-time.Hour), MinConfidence: 0.6, PrimaryModel: "big", ShadowModels: []string{"small", "new"},
		Verdicts: []Verdict{
			v("big", false, "s1", "BUY", 0.8, 1000), v("small", true, "s1", "BUY", 0.9, 200),
			v("big", false, "s2", "BUY", 0.7, 1200), v("small", true, "s2", "HOLD", 0.6, 300),
			v("big", false, "s3", "HOLD", 0.5, 1100), v("small", true, "s3", "", 0, 0), // small invalid
			v("big", false, "s4", "BUY", 0.9, 900), v("small", true, "s4", "BUY", 0.5, 250), // below threshold
		},
		Outcomes: map[string]Outcome{
			"s1": {Known: true, Win: true, ReturnPct: 2, Source: "trade"},
			"s2": {Known: true, Win: false, ReturnPct: -1, Source: "trade"},
			"s3": {Known: true, Win: false, ReturnPct: -0.5, Source: "replay"},
			// s4 pending
		},
	}
	b := Score(in)
	if b.Signals != 4 || b.Resolved != 3 || b.Baseline.Wins != 1 || *b.Baseline.WinRatePct != 33.3 {
		t.Fatalf("board %+v", b)
	}
	if len(b.Models) != 3 {
		t.Fatalf("models %+v", b.Models)
	}
	small, big, nw := b.Models[0], b.Models[1], b.Models[2]
	if small.Model != "small" || big.Model != "big" || nw.Model != "new" || nw.Verdicts != 0 || !nw.Active || nw.Rank != 3 {
		t.Fatalf("ranking %+v", b.Models)
	}
	// small: approves s1 (win) only -> correct s1,s2,s3 = 100%.
	if *small.AccuracyPct != 100 || small.Invalid != 1 || small.InvalidRate != 0.25 || small.Role != "shadow" || *small.PrecisionPct != 100 {
		t.Fatalf("small %+v", small)
	}
	// agreement with big's gate: s1 yes, s2 no, s3 yes (both veto), s4 no -> 50%.
	if small.AgreementN != 4 || *small.AgreementPct != 50 {
		t.Fatalf("agreement %+v", small)
	}
	// big: approves s1 (win), s2 (loss); vetoes s3 (loss) -> 2/3.
	if *big.AccuracyPct != 66.7 || big.ApprovedLoss != 1 || big.VetoedLosses != 1 || big.AgreementPct != nil || big.Role != "primary" {
		t.Fatalf("big %+v", big)
	}
	if *big.AvgReturnPct != 0.5 || *big.LiftPct != 33.4 || big.P95LatencyMs != 1200 || big.AvgLatencyMs != 1050 {
		t.Fatalf("big stats %+v", big)
	}
	if len(b.Recent) != 4 || !b.Recent[0].Verdicts["small"].Approves || b.Recent[3].Verdicts["small"].Approves || b.Recent[0].Outcome.Source == "" {
		t.Fatalf("recent %+v", b.Recent)
	}
}

func TestScoreEmpty(t *testing.T) {
	b := Score(Input{Now: open})
	if b.Models == nil || b.Recent == nil || b.ShadowModels == nil || b.Baseline.WinRatePct != nil {
		t.Fatalf("%+v", b)
	}
}

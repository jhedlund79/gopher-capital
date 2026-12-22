package regime

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// dailies builds n daily bars ending the session before day, with closes from f(i).
func dailies(sym string, n int, f func(i int) float64) []market.Bar {
	out := make([]market.Bar, n)
	start := time.Date(2026, 6, 1, 4, 0, 0, 0, time.UTC)
	for i := range n {
		c := f(i)
		out[i] = market.Bar{Symbol: sym, Timeframe: DailyTimeframe, Start: start.AddDate(0, 0, i), Open: c, High: c + 1, Low: c - 1, Close: c, Volume: 1000}
	}
	return out
}

func intraday(sym string, closes ...float64) []market.Bar {
	t := time.Date(2026, 12, 21, 14, 30, 0, 0, time.UTC)
	out := make([]market.Bar, len(closes))
	for i, c := range closes {
		out[i] = market.Bar{Symbol: sym, Timeframe: "5Min", Start: t.Add(time.Duration(i) * 5 * time.Minute), Open: c, High: c, Low: c, Close: c, Volume: 10}
	}
	return out
}

func TestClassify(t *testing.T) {
	c := DefaultConfig()
	up := dailies("SPY", 80, func(i int) float64 { return 400 + float64(i) })   // prev close 479
	down := dailies("SPY", 80, func(i int) float64 { return 500 - float64(i) }) // prev close 421
	cases := []struct {
		name string
		in   Input
		want Level
		why  string
	}{
		{"uptrend", Input{Symbol: "SPY", Daily: up, Intraday: intraday("SPY", 479.5, 480)}, RiskOn, "uptrend"},
		{"uptrend no intraday", Input{Symbol: "SPY", Daily: up}, RiskOn, "previous close"},
		{"downtrend", Input{Symbol: "SPY", Daily: down, Intraday: intraday("SPY", 420)}, RiskOff, "below both"},
		{"sell-off in uptrend", Input{Symbol: "SPY", Daily: up, Intraday: intraday("SPY", 482, 474)}, RiskOff, "sell-off"},
		{"caution drawdown", Input{Symbol: "SPY", Daily: up, Intraday: intraday("SPY", 482, 477.5)}, Neutral, "caution"},
		{"not enough data", Input{Symbol: "SPY", Daily: up[:30]}, Unknown, "only 30 daily bars"},
	}
	for _, tc := range cases {
		r := Classify(c, tc.in)
		if r.Level != tc.want || !strings.Contains(strings.Join(r.Reasons, " "), tc.why) {
			t.Errorf("%s: got %s %v", tc.name, r.Level, r.Reasons)
		}
	}
	r := Classify(c, Input{Symbol: "SPY", Daily: up, Intraday: intraday("SPY", 482, 474)})
	if r.DayHigh != 482 || r.DrawdownPct != -1.66 {
		t.Fatalf("drawdown: %+v", r)
	}
}

func TestCombineAndGate(t *testing.T) {
	c := DefaultConfig()
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	g := Combine(c, []Reading{{Symbol: "SPY", Level: RiskOn, Reasons: []string{"up"}}, {Symbol: "QQQ", Level: RiskOff, Reasons: []string{"down"}}}, now)
	if g.Level != RiskOff || !g.Blocks || g.Gate().Passed || !g.Gate().Blocking {
		t.Fatalf("worst wins and blocks: %+v", g)
	}
	c.RiskOffAction = ActionShrink
	g = Combine(c, g.Readings, now)
	if gt := g.Gate(); !gt.Passed || gt.Scale != 0.5 || g.Blocks {
		t.Fatalf("shrink: %+v", gt)
	}
	c.NeutralSizePct = 75
	g = Combine(c, []Reading{{Symbol: "SPY", Level: Unknown}}, now)
	if gt := g.Gate(); g.Level != Unknown || gt.Blocking || gt.Scale != 0.75 {
		t.Fatalf("unknown is neutral and informational: %+v", gt)
	}
	c.Enabled = false
	if Combine(c, g.Readings, now).Gate() != nil {
		t.Fatal("disabled filter must not gate")
	}
}

func TestValidate(t *testing.T) {
	if err := DefaultConfig().Validate(); err != nil {
		t.Fatal(err)
	}
	bad := []func(*Config){
		func(c *Config) { c.Symbols = []string{"AAPL"} },
		func(c *Config) { c.FastEMA = 60 },
		func(c *Config) { c.CautionDrawdownPct = 5 },
		func(c *Config) { c.RiskOffAction = "panic" },
		func(c *Config) { c.NeutralSizePct = 150 },
	}
	for i, mod := range bad {
		c := DefaultConfig()
		mod(&c)
		if c.Validate() == nil {
			t.Errorf("case %d should fail", i)
		}
	}
}

type fakeSource map[market.Timeframe][]market.Bar

func (f fakeSource) StoredBars(_ context.Context, sym string, tf market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	var out []market.Bar
	for _, b := range f[tf] {
		if b.Symbol == sym && !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}

// Evaluate must ignore today's daily bar (no lookahead) and incomplete intraday bars.
func TestEvaluateNoLookahead(t *testing.T) {
	c := DefaultConfig()
	start := time.Date(2026, 9, 1, 5, 0, 0, 0, time.UTC) // ~midnight ET
	var daily []market.Bar
	for i := range 111 {
		cl := 400 + float64(i)
		daily = append(daily, market.Bar{Symbol: "SPY", Timeframe: DailyTimeframe, Start: start.AddDate(0, 0, i), Close: cl, Open: cl, High: cl, Low: cl})
	}
	// "Today" (2026-12-20 ET) has a crash bar that must not be visible yet.
	todayStart := start.AddDate(0, 0, 110)
	daily[110].Close = 100
	sess := market.Session{Date: "2026-12-20", Open: todayStart.Add(9*time.Hour + 30*time.Minute), Close: todayStart.Add(16 * time.Hour)}
	now := sess.Open.Add(12 * time.Minute)
	in := intraday("SPY", 510, 509, 300) // third bar (still forming at now) must be ignored
	for i := range in {
		in[i].Start = sess.Open.Add(time.Duration(i) * 5 * time.Minute)
	}
	src := fakeSource{DailyTimeframe: daily, "5Min": in}
	g := Evaluate(context.Background(), c, src, src, "5Min", sess, now)
	r := g.Readings[0]
	if r.PrevClose != 509 || r.Price != 509 || r.PriceSource != "intraday" || g.Level != RiskOn {
		t.Fatalf("lookahead: %+v", g)
	}
}

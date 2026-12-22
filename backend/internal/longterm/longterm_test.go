package longterm

import (
	"context"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// synth builds n daily bars with a constant daily growth rate g.
func synth(sym string, start time.Time, n int, g float64, wiggle float64) []market.Bar {
	out := make([]market.Bar, 0, n)
	px := 100.0
	d := start
	for k := 0; len(out) < n; k++ {
		if wd := d.Weekday(); wd != time.Saturday && wd != time.Sunday {
			c := px * (1 + wiggle*math.Sin(float64(k)))
			out = append(out, market.Bar{Symbol: sym, Timeframe: "1Day", Start: d, Open: c, High: c, Low: c, Close: c, Volume: 1})
			px *= 1 + g
		}
		d = d.AddDate(0, 0, 1)
	}
	return out
}

var t0 = time.Date(2020, 1, 1, 5, 0, 0, 0, time.UTC)

func panelOf(t *testing.T, n int, growth map[string]float64) *Panel {
	t.Helper()
	bars := map[string][]market.Bar{}
	for s, g := range growth {
		bars[s] = synth(s, t0, n, g, 0.002)
	}
	p, err := BuildPanel(bars, "SPY")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestComputeFactors(t *testing.T) {
	p := panelOf(t, 300, map[string]float64{"SPY": 0.001})
	if _, ok := ComputeFactors(p.Closes["SPY"], 100); ok {
		t.Fatal("factors need a year of history")
	}
	f, ok := ComputeFactors(p.Closes["SPY"], 299)
	if !ok {
		t.Fatal("want factors")
	}
	want := math.Pow(1.001, daysYear-daysMonth) - 1
	if math.Abs(f.Momentum-want) > 0.01 || f.Trend <= 0 || f.Volatility <= 0 || f.Drawdown > 0.01 {
		t.Fatalf("factors %+v (want momentum ≈ %.3f)", f, want)
	}
}

func TestRankOrdersAndExcludes(t *testing.T) {
	p := panelOf(t, 300, map[string]float64{"SPY": 0.0005, "UP": 0.002, "MID": 0.001, "DOWN": -0.001, "AXP": 0.0008})
	cfg := Defaults()
	cfg.Universe = []string{"UP", "MID", "DOWN", "NEW"}
	cfg.TopN = 2
	cands := Rank(p, 299, cfg, nil)
	if cands[0].Symbol != "UP" || cands[0].Rank != 1 || cands[1].Symbol != "MID" {
		t.Fatalf("order: %+v", cands)
	}
	byS := map[string]Candidate{}
	for _, c := range cands {
		byS[c.Symbol] = c
	}
	if byS["DOWN"].Eligible || !strings.Contains(byS["DOWN"].Excluded, "200-day") {
		t.Fatalf("DOWN should be excluded for downtrend: %+v", byS["DOWN"])
	}
	if byS["NEW"].Eligible || byS["NEW"].Excluded != "no price data" {
		t.Fatalf("NEW: %+v", byS["NEW"])
	}
	if _, ok := byS["AXP"]; !ok {
		t.Fatal("holdings are always ranked")
	}
	if len(Top(cands, 2)) != 2 || len(byS["UP"].Reasons) < 4 {
		t.Fatal("top / reasons")
	}
}

func TestNewsNudgeAndVeto(t *testing.T) {
	p := panelOf(t, 300, map[string]float64{"SPY": 0.0005, "A": 0.0012, "B": 0.0011, "C": 0.0010})
	cfg := Defaults()
	cfg.Universe, cfg.Holdings = []string{"A", "B", "C"}, nil
	got := Rank(p, 299, cfg, map[string]NewsScore{
		"A": {Score: -1, RedFlag: true, Summary: "Fraud probe."},
		"B": {Score: 1, Summary: "Great quarter."},
		"C": {Error: "ollama unreachable"},
	})
	if got[0].Symbol != "B" || got[0].NewsAdj != 0.5 {
		t.Fatalf("B should lead with a +0.5 nudge: %+v", got[0])
	}
	for _, c := range got {
		if c.Symbol == "A" && (c.Eligible || !strings.Contains(c.Excluded, "news")) {
			t.Fatalf("A should be vetoed: %+v", c)
		}
		if c.Symbol == "C" && c.NewsAdj != 0 {
			t.Fatal("failed AI must not nudge")
		}
	}
}

func TestParseNewsReply(t *testing.T) {
	if ns, err := ParseNewsReply(`{"score":0.4,"red_flag":false,"summary":"Solid demand."}`); err != nil || ns.Score != 0.4 {
		t.Fatalf("%v %+v", err, ns)
	}
	for _, bad := range []string{``, `{"score":2,"red_flag":false,"summary":"x"}`, `{"score":0.1}`, `{"score":0,"red_flag":false,"summary":"x","buy":true}`, `not json`} {
		if _, err := ParseNewsReply(bad); err == nil {
			t.Fatalf("want error for %q", bad)
		}
	}
}

func TestBacktestBeatsFlatBenchmarkAndNoLookahead(t *testing.T) {
	p := panelOf(t, 1000, map[string]float64{"SPY": 0.0003, "UP": 0.0015, "MID": 0.0008, "DOWN": -0.0005})
	cfg := Defaults()
	cfg.Universe, cfg.Holdings, cfg.TopN = []string{"UP", "MID", "DOWN"}, nil, 1
	res, err := Backtest(p, cfg, p.Dates[0], p.Dates[len(p.Dates)-1])
	if err != nil {
		t.Fatal(err)
	}
	if res.Strategy.TotalReturn <= res.BenchStats.TotalReturn || res.Periods < 20 {
		t.Fatalf("strategy %+v vs bench %+v, periods %d", res.Strategy, res.BenchStats, res.Periods)
	}
	for _, r := range res.Rebalances {
		if r.TradeDate <= r.SignalDate {
			t.Fatalf("trade must follow the signal day: %+v", r)
		}
		if len(r.Picks) != 1 || r.Picks[0] != "UP" {
			t.Fatalf("picks %+v", r.Picks)
		}
	}
	if res.AvgTurnover != 0 || res.Curve[0].Strategy != startEquity*(1-cfg.CostBps/10_000) || len(res.Years) < 3 || len(res.Caveats) == 0 {
		t.Fatalf("turnover %v start %v years %d", res.AvgTurnover, res.Curve[0].Strategy, len(res.Years))
	}
}

func TestBacktestCashWhenNothingQualifies(t *testing.T) {
	p := panelOf(t, 600, map[string]float64{"SPY": 0.0005, "DOWN": -0.001})
	cfg := Defaults()
	cfg.Universe, cfg.Holdings = []string{"DOWN", "DOWN2"}, nil
	res, err := Backtest(p, cfg, p.Dates[0], p.Dates[len(p.Dates)-1])
	if err != nil {
		t.Fatal(err)
	}
	if res.Strategy.TotalReturn != 0 {
		t.Fatalf("all cash should be flat: %+v", res.Strategy)
	}
}

type fakeData struct{ bars map[string][]market.Bar }

func (f fakeData) AdjustedDaily(_ context.Context, syms []string, _, _ time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	return f.bars, market.FeedIEX, "", nil
}

type fakeNews struct{}

func (fakeNews) News(_ context.Context, syms []string, _ time.Time, _ int) ([]market.NewsArticle, error) {
	return []market.NewsArticle{{Headline: syms[0] + " wins big contract", Symbols: syms}, {Headline: "Other co news", Symbols: []string{"ZZZ"}}}, nil
}

type fakeScorer struct{ seen map[string][]string }

func (f fakeScorer) ScoreNews(_ context.Context, sym string, hs []string) NewsScore {
	f.seen[sym] = hs
	return NewsScore{Score: 0.2, Summary: "ok", Headlines: hs}
}

type memStore map[string][]byte

func (m memStore) LoadLongterm(_ context.Context, k string) ([]byte, bool, error) {
	b, ok := m[k]
	return b, ok, nil
}
func (m memStore) SaveLongterm(_ context.Context, k string, b []byte, _ time.Time) error {
	m[k] = b
	return nil
}

func TestServiceRankingWithHoldingAndPersistence(t *testing.T) {
	bars := map[string][]market.Bar{}
	for s, g := range map[string]float64{"SPY": 0.0005, "UP": 0.002, "MID": 0.001, "AXP": 0.0004} {
		bars[s] = synth(s, t0, 700, g, 0.002)
	}
	sc := fakeScorer{seen: map[string][]string{}}
	st := memStore{}
	s := New(context.Background(), Options{Data: fakeData{bars}, News: fakeNews{}, Scorer: sc, Store: st,
		Now: func() time.Time { return bars["SPY"][699].Start.AddDate(0, 0, 1) }})
	cfg := Defaults()
	cfg.Universe, cfg.TopN = []string{"UP", "MID"}, 1
	if err := s.SetConfig(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRanking(); err != nil {
		t.Fatal(err)
	}
	if err := s.StartRanking(); err != ErrBusy && err != nil {
		t.Fatalf("second start: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.View().Status.Running && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	v := s.View()
	if v.Status.LastError != "" || v.Ranking == nil {
		t.Fatalf("status %+v", v.Status)
	}
	r := v.Ranking
	if len(r.Top) != 1 || r.Top[0].Symbol != "UP" || !r.NewsUsed || r.NewsChecked != 3 {
		t.Fatalf("ranking %+v", r)
	}
	if len(r.Holdings) != 1 || r.Holdings[0].Symbol != "AXP" || r.Holdings[0].InTop || r.Holdings[0].Standing == "" {
		t.Fatalf("holding %+v", r.Holdings)
	}
	if hs := sc.seen["UP"]; len(hs) != 1 || !strings.Contains(hs[0], "UP") {
		t.Fatalf("only the stock's own headlines go to the AI: %v", hs)
	}
	s2 := New(context.Background(), Options{Data: fakeData{bars}, Store: st})
	if v2 := s2.View(); v2.Ranking == nil || v2.Config.TopN != 1 {
		t.Fatal("state should survive a restart")
	}
}

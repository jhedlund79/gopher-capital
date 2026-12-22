package longterm

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

func studyConfig(top int, universe ...string) Config {
	cfg := Defaults()
	cfg.Universe, cfg.Holdings, cfg.TopN = universe, nil, top
	return cfg
}

func TestStudyMeasuresPicksAfterTheSignal(t *testing.T) {
	p := panelOf(t, 1200, map[string]float64{"SPY": 0.0003, "UP": 0.0015, "MID": 0.0008, "FLAT": 0.0001})
	ev := Study(p, studyConfig(1, "UP", "MID", "FLAT"), p.Dates[0], p.Dates[len(p.Dates)-1])
	if len(ev.Horizons) != 4 {
		t.Fatalf("horizons %+v", ev.Horizons)
	}
	h := ev.horizon()
	want := math.Pow(1.0015, holdDays) - 1 - 0.002
	if h.Starts < minStarts || h.Picks != h.Starts || math.Abs(h.Return-want) > 0.01 {
		t.Fatalf("6 months %+v, want return near %.3f", h, want)
	}
	if h.Return <= h.List || h.List <= h.Benchmark || h.BeatBench != 1 || h.Lost != 0 || h.Best != "UP" {
		t.Fatalf("6 months %+v", h)
	}
	if h.Separate >= h.Starts || h.Separate < 5 {
		t.Fatalf("overlapping starts must not count as separate tries: %+v", h)
	}
	if r := ev.symbol("UP"); r == nil || r.Months != h.Starts || r.Beat != r.Months || ev.symbol("MID") != nil {
		t.Fatalf("records %+v", ev.Symbols)
	}
	// A later crash must not change which picks were made, only their results.
	q := panelOf(t, 1200, map[string]float64{"SPY": 0.0003, "UP": 0.0015, "MID": 0.0008, "FLAT": 0.0001})
	for i := 600; i < 1200; i++ {
		q.Closes["UP"][i] *= 0.5
	}
	if ev2 := Study(q, ev.Config, q.Dates[0], q.Dates[595]); ev2.horizon().Lost != 0 {
		t.Fatalf("prices after the end of the test were used: %+v", ev2.horizon())
	}
}

func passing(cfg Config) *Evidence {
	return &Evidence{GeneratedAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Config: cfg, Years: 5, Horizons: []Horizon{{Days: holdDays, Months: 6, Starts: 54, Picks: 540, Separate: 9,
		Return: 0.11, Benchmark: 0.07, List: 0.09, BeatBench: 0.55, Lost: 0.3, Best: "NVDA", EdgeWithoutBest: 0.01}},
		Symbols: []SymbolRecord{{Symbol: "BAD", Months: 12, Return: 0.01, Benchmark: 0.06, Beat: 3}, {Symbol: "GOOD", Months: 20, Return: 0.2, Benchmark: 0.06, Beat: 15}}}
}

func TestRecommend(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	hs := []string{"headline"}
	cfg := studyConfig(10, "GOOD", "BAD", "NEW", "SAD", "MUTE", "QUIET", "AXP")
	cfg.Holdings = []string{"AXP"}
	r := &Ranking{AsOf: "2026-12-21", GeneratedAt: now.Add(-time.Hour), Config: cfg, Eligible: 7}
	for i, s := range []struct {
		sym  string
		news *NewsScore
	}{
		{"BAD", &NewsScore{Score: 0.8, Headlines: hs}}, {"GOOD", &NewsScore{Score: 0.5, Headlines: hs, Summary: "Good quarter."}},
		{"NEW", &NewsScore{Score: 0, Headlines: hs}}, {"SAD", &NewsScore{Score: -0.5, Headlines: hs}},
		{"MUTE", &NewsScore{Error: "ollama unreachable", Headlines: hs}}, {"QUIET", &NewsScore{Summary: "No headlines in the window."}},
		{"AXP", &NewsScore{Score: 1, Headlines: hs}},
	} {
		r.Top = append(r.Top, Candidate{Symbol: s.sym, Rank: i + 1, Eligible: true, News: s.news})
	}
	buys := func(ev *Evidence, at time.Time) string {
		var out []string
		for _, x := range Recommend(r, ev, at).Items {
			if x.Action == "buy" {
				out = append(out, x.Symbol)
			}
		}
		return strings.Join(out, ",")
	}
	if got := buys(passing(cfg), now); got != "GOOD,NEW" {
		t.Fatalf("buys %q", got)
	}
	rec := Recommend(r, passing(cfg), now)
	if len(rec.Owned) != 1 || rec.Owned[0] != "AXP" || len(rec.Items) != 6 || rec.Items[2].Symbol != "BAD" {
		t.Fatalf("a stock Jason owns is never recommended, buys come first: %+v", rec)
	}
	// Everything that is missing or wrong means no buy at all.
	other := cfg
	other.TopN = 5
	noSPY, noList, oneStock, short := passing(cfg), passing(cfg), passing(cfg), passing(cfg)
	noSPY.Horizons[0].Benchmark = 0.12
	noList.Horizons[0].List = 0.12
	oneStock.Horizons[0].EdgeWithoutBest = -0.01
	short.Horizons[0].Starts = 10
	old := passing(cfg)
	old.GeneratedAt = now.AddDate(0, 0, -50)
	for name, ev := range map[string]*Evidence{"no test": nil, "other settings": passing(other), "behind SPY": noSPY, "behind the list": noList, "one lucky stock": oneStock, "short history": short, "old test": old} {
		if got := buys(ev, now); got != "" {
			t.Errorf("%s: buys %q", name, got)
		}
	}
	if got := buys(passing(cfg), now.Add(11*24*time.Hour)); got != "" {
		t.Errorf("old ranking: buys %q", got)
	}
	if Recommend(nil, nil, now) != nil {
		t.Error("nothing without a ranking")
	}
}

func TestCallsAreFollowedForSixMonths(t *testing.T) {
	p := panelOf(t, 400, map[string]float64{"SPY": 0.0005, "UP": 0.002})
	made := p.Dates[200].Add(20 * time.Hour) // the evening of day 200
	r := &Ranking{AsOf: market.ExchangeDate(p.Dates[200]), GeneratedAt: made, Config: studyConfig(1, "UP", "MID")}
	rec := &Recommendations{Items: []Recommendation{{Symbol: "UP", Action: "buy"}, {Symbol: "MID", Action: "watch"}}}
	calls := record(nil, rec, r, made)
	if len(calls) != 1 || calls[0].Symbol != "UP" || len(record(calls, rec, r, made)) != 1 {
		t.Fatalf("one open call per stock: %+v", calls)
	}
	until := func(n int) *Panel {
		q := &Panel{Dates: p.Dates[:n], Closes: map[string][]float64{}}
		for s, c := range p.Closes {
			q.Closes[s] = c[:n]
		}
		return q
	}
	if got := follow(calls, until(201)); got[0].TradeDate != "" || got[0].Days != 0 {
		t.Fatalf("no result before the first close after the call: %+v", got[0])
	}
	got := follow(calls, until(231))
	if got[0].TradeDate != market.ExchangeDate(p.Dates[201]) || got[0].Days != 29 || got[0].Done || got[0].Return <= got[0].BenchRet {
		t.Fatalf("after 29 days: %+v", got[0])
	}
	got = follow(got, p)
	want := p.Closes["UP"][201+holdDays]/p.Closes["UP"][201] - 1 - 0.002
	if !got[0].Done || got[0].Days != holdDays || math.Abs(got[0].Return-want) > 1e-9 {
		t.Fatalf("finished: %+v, want %.4f", got[0], want)
	}
	if tr := trackOf(got); tr.Finished != 1 || tr.Beat != 1 || tr.Followed != 1 {
		t.Fatalf("track %+v", tr)
	}
	if len(record(got, rec, r, made)) != 2 {
		t.Fatal("a finished stock can be called again")
	}
}

func TestRefreshTestsRecordsAndRepeatsWeekly(t *testing.T) {
	bars := map[string][]market.Bar{}
	for s, g := range map[string]float64{"SPY": 0.0003, "UP": 0.0015, "UQ": 0.0014, "MID": 0.0006, "LOW": 0.0004} {
		bars[s] = synth(s, t0, 1200, g, 0.002)
	}
	now := bars["SPY"][1199].Start.AddDate(0, 0, 1) // midnight: outside trading hours
	st := memStore{}
	s := New(context.Background(), Options{Data: fakeData{bars}, News: fakeNews{}, Scorer: fakeScorer{seen: map[string][]string{}}, Store: st, Now: func() time.Time { return now }})
	if err := s.SetConfig(context.Background(), studyConfig(2, "UP", "UQ", "MID", "LOW")); err != nil {
		t.Fatal(err)
	}
	wait := func() View {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); s.View().Status.Running && time.Now().Before(end); {
			time.Sleep(5 * time.Millisecond)
		}
		v := s.View()
		if v.Status.Running || v.Status.LastError != "" {
			t.Fatalf("status %+v", v.Status)
		}
		return v
	}
	s.Tick()
	if v := wait(); v.Ranking != nil || v.Recommendations != nil {
		t.Fatal("nothing runs before the first refresh by hand")
	}
	if err := s.StartRanking(); err != nil {
		t.Fatal(err)
	}
	v := wait()
	rec := v.Recommendations
	if v.Backtest == nil || v.Backtest.Evidence == nil || rec.Method.State != For || rec.Items[0].Action != "buy" || rec.Track.Calls != 2 {
		t.Fatalf("refresh should test, recommend and record: %+v", rec)
	}
	if r := New(context.Background(), Options{Store: st, Now: func() time.Time { return now }}).View().Recommendations; r == nil || len(r.Calls) != 2 {
		t.Fatalf("calls survive a restart: %+v", r)
	}
	first := v.Ranking.GeneratedAt
	now = now.Add(6 * 24 * time.Hour)
	s.Tick()
	if v = wait(); !v.Ranking.GeneratedAt.Equal(first) {
		t.Fatal("refreshed too early")
	}
	now = now.Add(24 * time.Hour)
	s.Tick()
	if v = wait(); v.Ranking.GeneratedAt.Equal(first) || v.Recommendations.Track.Calls != 2 {
		t.Fatalf("a week later: %+v", v.Recommendations)
	}
}

// readFails refuses to read the recorded calls until told otherwise.
type readFails struct {
	memStore
	fail bool
}

func (r *readFails) LoadLongterm(ctx context.Context, k string) ([]byte, bool, error) {
	if r.fail && k == keyCalls {
		return nil, false, errors.New("disk error")
	}
	return r.memStore.LoadLongterm(ctx, k)
}

func TestCallsAreNeverOverwrittenUnread(t *testing.T) {
	ctx := context.Background()
	st := &readFails{memStore: memStore{keyCalls: []byte(`[{"symbol":"OLD","benchmark":"SPY","days":126,"done":true}]`)}, fail: true}
	s := New(ctx, Options{Store: st})
	if err := s.recordBuys(ctx); err == nil {
		t.Fatal("want an error while the calls cannot be read")
	}
	st.fail = false
	if err := s.recordBuys(ctx); err != nil || len(s.calls) != 1 || !strings.Contains(string(st.memStore[keyCalls]), "OLD") {
		t.Fatalf("%v %+v", err, s.calls)
	}
}

func TestOpenCallSurvivesChangedSettingsAndALongBreak(t *testing.T) {
	bars := map[string][]market.Bar{}
	for s, g := range map[string]float64{"SPY": 0.0003, "QQQ": 0.0004, "UP": 0.0015, "MID": 0.0006, "OLD": 0.001} {
		bars[s] = synth(s, t0, 1400, g, 0)
	}
	now := bars["SPY"][1399].Start.AddDate(0, 0, 1)
	d := &rangeData{bars: bars}
	made := now.AddDate(-2, 0, 0) // longer ago than a ranking normally looks back
	s := New(context.Background(), Options{Data: d, Now: func() time.Time { return now }})
	s.calls = []Call{{Symbol: "OLD", Benchmark: "SPY", MadeAt: made}}
	cfg := studyConfig(1, "UP", "MID")
	cfg.Benchmark = "QQQ"
	r, p, err := s.rank(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.setRanking(context.Background(), r, p); err != nil {
		t.Fatal(err)
	}
	if c := s.calls[0]; !c.Done || c.Return <= c.BenchRet || !tradableAfter(c.TradeDate, made) {
		t.Fatalf("call %+v", c)
	}
}

// rangeData serves only the symbols and dates asked for.
type rangeData struct{ bars map[string][]market.Bar }

func (d *rangeData) AdjustedDaily(_ context.Context, syms []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	out := map[string][]market.Bar{}
	for _, s := range syms {
		out[s] = nil
		for _, b := range d.bars[s] {
			if !b.Start.Before(from) && !b.Start.After(to) {
				out[s] = append(out[s], b)
			}
		}
	}
	return out, market.FeedSIP, "", nil
}

func TestWeeklyRefreshAndPortfolioTakeTurns(t *testing.T) {
	d := &failingData{}
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) // a Sunday
	s := New(context.Background(), Options{Data: d, Now: func() time.Time { return now }})
	s.ranking = &Ranking{GeneratedAt: now.AddDate(0, 0, -8)}
	s.portfolio = newPortfolio(100000, "SPY", now)
	kinds := map[string]int{}
	for range 4 {
		s.Tick()
		for s.View().Status.Running {
			time.Sleep(time.Millisecond)
		}
		kinds[s.View().Status.Kind]++
	}
	if kinds["ranking"] != 2 || kinds["portfolio"] != 2 {
		t.Fatalf("jobs run: %v", kinds)
	}
}

type failingData struct{}

func (*failingData) AdjustedDaily(context.Context, []string, time.Time, time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	return nil, "", "", errors.New("offline")
}

// longFails refuses the long download of the past-price test while fail is set.
type longFails struct {
	rangeData
	now  time.Time
	fail bool
}

func (d *longFails) AdjustedDaily(ctx context.Context, syms []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	if d.fail && from.Before(d.now.AddDate(-3, 0, 0)) {
		return nil, "", "", errors.New("timeout")
	}
	return d.rangeData.AdjustedDaily(ctx, syms, from, to)
}

func TestFailedTestIsTriedAgain(t *testing.T) {
	bars := map[string][]market.Bar{}
	for s, g := range map[string]float64{"SPY": 0.0003, "UP": 0.0015, "UQ": 0.0014, "MID": 0.0006, "LOW": 0.0004} {
		bars[s] = synth(s, t0, 1400, g, 0.002)
	}
	now := bars["SPY"][1399].Start.AddDate(0, 0, 1)
	d := &longFails{rangeData: rangeData{bars}, now: now, fail: true}
	s := New(context.Background(), Options{Data: d, News: fakeNews{}, Scorer: fakeScorer{seen: map[string][]string{}}, Now: func() time.Time { return now }})
	if err := s.SetConfig(context.Background(), studyConfig(2, "UP", "UQ", "MID", "LOW")); err != nil {
		t.Fatal(err)
	}
	wait := func() View {
		for s.View().Status.Running {
			time.Sleep(time.Millisecond)
		}
		return s.View()
	}
	if err := s.StartRanking(); err != nil {
		t.Fatal(err)
	}
	if v := wait(); v.Ranking == nil || v.Status.LastError == "" || v.Recommendations.Items[0].Action != "watch" {
		t.Fatalf("the ranking stays, but nothing is a buy: %+v", v.Status)
	}
	d.fail = false
	s.Tick()
	if v := wait(); v.Backtest != nil {
		t.Fatal("tried again too soon")
	}
	now = now.Add(time.Hour)
	s.Tick()
	v := wait()
	if v.Status.LastError != "" || v.Recommendations.Items[0].Action != "buy" || v.Recommendations.Track.Calls != 2 {
		t.Fatalf("after the second try: %+v %+v", v.Status, v.Recommendations)
	}
}

package longterm

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// clockData serves only bars complete at the current time and can rewrite
// history the way a split or dividend adjustment does.
type clockData struct {
	bars  map[string][]market.Bar
	now   *time.Time
	scale map[string]float64
	fail  bool
	calls int
}

func (d *clockData) AdjustedDaily(_ context.Context, syms []string, from, to time.Time) (map[string][]market.Bar, market.Feed, string, error) {
	d.calls++
	if d.fail {
		return nil, "", "", errors.New("offline")
	}
	out := map[string][]market.Bar{}
	for _, s := range syms {
		k := 1.0
		if v, ok := d.scale[s]; ok {
			k = v
		}
		for _, b := range d.bars[s] {
			if b.Start.Before(from) || !market.IsComplete(b, *d.now) || b.Start.After(to) {
				continue
			}
			b.Close *= k
			out[s] = append(out[s], b)
		}
	}
	return out, market.FeedSIP, "", nil
}

func tickAndWait(t *testing.T, s *Service) {
	t.Helper()
	s.Tick()
	for end := time.Now().Add(5 * time.Second); s.View().Status.Running; {
		if time.Now().After(end) {
			t.Fatal("job did not finish")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestPortfolioFollowsMonthlyRankingForward(t *testing.T) {
	ctx := context.Background()
	d := &clockData{bars: map[string][]market.Bar{}, scale: map[string]float64{}}
	for s, g := range map[string]float64{"SPY": 0.0003, "UP": 0.002, "MID": 0.001, "DOWN": -0.001} {
		d.bars[s] = synth(s, t0, 700, g, 0)
	}
	now := d.bars["SPY"][400].Start.Add(20 * time.Hour) // 20:00 New York on a trading day
	d.now = &now
	st := memStore{}
	opts := Options{Data: d, Store: st, Now: func() time.Time { return now }}
	s := New(ctx, opts)
	cfg := Defaults()
	cfg.Universe, cfg.Holdings, cfg.TopN = []string{"UP", "MID", "DOWN"}, nil, 1
	cfg.NoAutoRefresh = true // only the portfolio downloads here
	if err := s.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.StopPortfolio(ctx); !errors.Is(err, ErrNoPortfolio) {
		t.Fatalf("stop without one: %v", err)
	}
	if err := s.StartPortfolio(ctx, 100000, false); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPortfolio(ctx, 100000, false); !errors.Is(err, ErrPortfolioExists) {
		t.Fatalf("second start: %v", err)
	}
	tickAndWait(t, s)
	p := s.View().Portfolio
	if p.Pending == nil || len(p.Positions) != 0 || len(p.Points) != 0 {
		t.Fatalf("a ranking must wait for the next close: %+v %s", p, s.View().Status.LastError)
	}
	signalAt := p.Pending.GeneratedAt
	calls := d.calls
	tickAndWait(t, s)
	if d.calls != calls {
		t.Fatal("a second check on the same day downloaded again")
	}
	for range 70 {
		now = now.AddDate(0, 0, 1)
		tickAndWait(t, s)
		if e := s.View().Status.LastError; e != "" {
			t.Fatal(e)
		}
	}
	p = s.View().Portfolio
	if len(p.Trades) < 3 || !tradableAfter(p.Trades[0].TradeDate, signalAt) {
		t.Fatalf("trades %+v", p.Trades)
	}
	for i, tr := range p.Trades {
		if tr.TradeDate <= tr.SignalDate {
			t.Fatalf("traded on data it was ranked with: %+v", tr)
		}
		if i > 0 && (tr.TradeDate[:7] == p.Trades[i-1].TradeDate[:7] || tr.Cost > 1) {
			t.Fatalf("one cheap rebalance a month when the pick stays: %+v", p.Trades)
		}
	}
	if len(p.Positions) != 1 || p.Positions[0].Symbol != "UP" || p.Stats.Return <= p.Stats.BenchmarkReturn || p.Stats.BenchmarkReturn <= 0 {
		t.Fatalf("%+v", p.Stats)
	}
	seen := map[string]bool{}
	for _, pt := range p.Points {
		if seen[pt.Date] {
			t.Fatalf("day %s counted twice", pt.Date)
		}
		seen[pt.Date] = true
	}

	// A split-style rewrite of history changes nothing.
	before := p.Stats.Value
	d.scale["UP"] = 0.5
	s = New(ctx, opts) // restart
	now = now.AddDate(0, 0, 1)
	tickAndWait(t, s)
	after := s.View().Portfolio.Stats.Value
	if math.Abs(float64(after-before))/float64(before) > 0.01 {
		t.Fatalf("value jumped from %s to %s after a history adjustment", before, after)
	}

	// A failed download changes nothing and is retried the same day.
	d.fail = true
	now = now.AddDate(0, 0, 1)
	n := len(s.View().Portfolio.Points)
	tickAndWait(t, s)
	if s.View().Status.LastError == "" || len(s.View().Portfolio.Points) != n {
		t.Fatal("failure should be reported without changing the portfolio")
	}
	d.fail = false
	tickAndWait(t, s)
	if s.View().Status.LastError != "" {
		t.Fatal(s.View().Status.LastError)
	}

	if err := s.StopPortfolio(ctx); err != nil {
		t.Fatal(err)
	}
	calls = d.calls
	now = now.AddDate(0, 0, 3)
	tickAndWait(t, s)
	if d.calls != calls || len(s.View().Portfolio.Points) == 0 {
		t.Fatal("a stopped portfolio must keep its history and do nothing")
	}
}

func TestPortfolioEmptySlotsStayInCash(t *testing.T) {
	p := newPortfolio(100000, "SPY", t0)
	p.Pending = &Pending{Picks: []string{"A", "GONE"}, Slots: 4, CostBps: 10}
	v := p.rebalance("2026-01-05", 100000, func(s string) bool { return s == "A" })
	if len(p.Positions) != 1 || p.Positions[0].Cost != 24993 || v != 99975 || p.Cash+p.Positions[0].Cost != v {
		t.Fatalf("%+v cash %s value %s", p.Positions, p.Cash, v)
	}
}

func TestQuietHours(t *testing.T) {
	for at, want := range map[string]bool{
		"2026-12-21T10:00:00-05:00": false, "2026-12-21T16:30:00-05:00": false, "2026-12-21T07:30:00-05:00": true,
		"2026-12-21T17:05:00-05:00": true, "2026-12-20T12:00:00-05:00": true,
	} {
		ts, _ := time.Parse(time.RFC3339, at)
		if Quiet(ts) != want {
			t.Errorf("%s: quiet != %v", at, want)
		}
	}
}

// A holding whose prices end keeps its last close and is flagged.
func TestPortfolioDelistedHolding(t *testing.T) {
	p := newPortfolio(100000, "SPY", t0)
	p.Pending = &Pending{Picks: []string{"A", "GONE"}, Slots: 2, CostBps: 0}
	spy, a, gone := synth("SPY", t0, 30, 0, 0), synth("A", t0, 30, 0, 0), synth("GONE", t0, 10, 0, 0)
	for n, want := range map[int]bool{12: false, 20: true} {
		q := p.clone()
		pn, err := BuildPanel(map[string][]market.Bar{"SPY": spy[:n], "A": a[:n], "GONE": gone}, "SPY")
		if err != nil {
			t.Fatal(err)
		}
		if err := q.advance(pn); err != nil || len(q.Positions) != 2 || q.Positions[1].Stale != want || q.Positions[0].Stale || q.Positions[1].Value != 50000 {
			t.Errorf("%d days: %v %+v", n, err, q.Positions)
		}
	}
}

// No ranking while the newest day's prices are still coming in, so the
// portfolio does not sell everything.
func TestRankingWaitsForTheLatestCloses(t *testing.T) {
	panel := func(latest map[string]bool) *Panel {
		m := map[string][]market.Bar{"SPY": synth("SPY", t0, 30, 0, 0), "OLD": synth("OLD", t0, 10, 0, 0)}
		for _, s := range []string{"A", "B", "C"} {
			m[s] = synth(s, t0, 30, 0, 0)
			if !latest[s] {
				m[s] = m[s][:29]
			}
		}
		p, err := BuildPanel(m, "SPY")
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	syms := []string{"A", "B", "C", "OLD"}
	for _, c := range []struct {
		latest map[string]bool
		ok     bool
	}{
		{map[string]bool{}, false},
		{map[string]bool{"A": true}, false},
		{map[string]bool{"A": true, "B": true}, true}, // one halted stock
		{map[string]bool{"A": true, "B": true, "C": true}, true},
	} {
		if err := latestDayComplete(panel(c.latest), syms, 29); (err == nil) != c.ok {
			t.Errorf("%v: %v", c.latest, err)
		}
	}
}

// A day is only valued and traded once every holding has its close.
func TestPortfolioWaitsForLateCloses(t *testing.T) {
	ctx := context.Background()
	d := &clockData{bars: map[string][]market.Bar{"SPY": synth("SPY", t0, 420, 0, 0), "UP": synth("UP", t0, 420, 0.002, 0), "MID": synth("MID", t0, 420, 0.001, 0)}}
	now := d.bars["SPY"][400].Start.Add(25 * time.Hour)
	d.now = &now
	st := memStore{}
	s := New(ctx, Options{Data: d, Store: st, Now: func() time.Time { return now }})
	cfg := Defaults()
	cfg.Universe, cfg.Holdings, cfg.TopN = []string{"UP", "MID"}, nil, 1
	if err := s.SetConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if err := s.StartPortfolio(ctx, 100000, false); err != nil {
		t.Fatal(err)
	}
	tickAndWait(t, s)
	if s.View().Portfolio.Pending == nil {
		t.Fatal(s.View().Status.LastError)
	}
	full := d.bars["UP"]
	d.bars["UP"] = full[:401] // the next close is late
	now = d.bars["SPY"][401].Start.Add(25 * time.Hour)
	day := market.ExchangeDate(d.bars["SPY"][401].Start)
	tickAndWait(t, s)
	if v := s.View(); len(v.Portfolio.Trades) != 0 || v.Portfolio.LastDate >= day || v.Status.LastError == "" {
		t.Fatalf("traded without the close: %+v %q", v.Portfolio, v.Status.LastError)
	}
	d.bars["UP"] = full
	tickAndWait(t, s)
	if v := s.View(); len(v.Portfolio.Trades) != 1 || v.Portfolio.Trades[0].TradeDate != day || v.Status.LastError != "" {
		t.Fatalf("not traded once the close came: %+v %q", v.Portfolio, v.Status.LastError)
	}
	// Halted: the first day without a close waits for the next one only.
	d.bars["UP"] = slices.Clone(full[:402])
	for k, want := range map[int]int{402: 401, 403: 403} {
		now = d.bars["SPY"][k].Start.Add(25 * time.Hour)
		s2 := New(ctx, Options{Data: d, Store: maps.Clone(st), Now: func() time.Time { return now }})
		tickAndWait(t, s2)
		if got, want := s2.View().Portfolio.LastDate, market.ExchangeDate(d.bars["SPY"][want].Start); got != want {
			t.Errorf("halted, day %d: valued to %s, want %s", k, got, want)
		}
	}
	// The benchmark's own close is late: only the calendar shows it.
	d.bars["UP"], d.bars["SPY"] = full, d.bars["SPY"][:402]
	now = full[402].Start.Add(25 * time.Hour)
	var sess []market.Session
	for _, b := range full[395:410] {
		sess = append(sess, market.Session{Date: market.ExchangeDate(b.Start), Open: b.Start.Add(9 * time.Hour), Close: b.Start.Add(15 * time.Hour)})
	}
	s = New(ctx, Options{Data: d, Store: st, Now: func() time.Time { return now },
		Calendar: func(context.Context) (*market.Calendar, error) { return market.NewCalendar(sess, "", ""), nil }})
	tickAndWait(t, s)
	if e := s.View().Status.LastError; !strings.Contains(e, "SPY") {
		t.Errorf("late benchmark close not reported: %q", e)
	}
}

// A holding the provider no longer prices keeps its last value, is flagged,
// and is sold at the next rebalance.
func TestPortfolioHoldingWithoutPrices(t *testing.T) {
	p := newPortfolio(100000, "SPY", t0)
	p.Pending = &Pending{Picks: []string{"A", "GONE"}, Slots: 2, CostBps: 0}
	spy, a, gone := synth("SPY", t0, 30, 0, 0), synth("A", t0, 30, 0, 0), synth("GONE", t0, 30, 0, 0)
	panel := func(n int, more map[string][]market.Bar) *Panel {
		m := map[string][]market.Bar{"SPY": spy[:n], "A": a[:n]}
		for s, b := range more {
			m[s] = b[:n]
		}
		out, err := BuildPanel(m, "SPY")
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if err := p.advance(panel(10, map[string][]market.Bar{"GONE": gone})); err != nil || len(p.Positions) != 2 {
		t.Fatalf("%v %+v", err, p.Positions)
	}
	if err := p.advance(panel(15, nil)); err != nil {
		t.Fatalf("one missing stock must not stop the portfolio: %v", err)
	}
	if x := p.Positions[1]; !x.Stale || x.Value != 50000 || p.Positions[0].Stale || p.Stats.Value != 100000 {
		t.Fatalf("%+v %+v", p.Positions, p.Stats)
	}
	// The ticker is reused by another company with newer prices only.
	reused := map[string][]market.Bar{"SPY": spy[:17], "A": a[:17], "GONE": gone[15:17]}
	if pn, err := BuildPanel(reused, "SPY"); err != nil || p.advance(pn) != nil || !p.Positions[1].Stale || p.Stats.Value != 100000 {
		t.Fatalf("reused ticker: %v %+v", err, p.Positions)
	}
	p.Pending = &Pending{Picks: []string{"A", "GONE"}, Slots: 2, CostBps: 0}
	if err := p.advance(panel(20, nil)); err != nil || len(p.Positions) != 1 || p.Positions[0].Symbol != "A" || p.Stats.Value != 100000 {
		t.Fatalf("%v %+v", err, p.Positions)
	}
}

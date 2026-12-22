package storage

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

func TestMarketStoreBarsRoundTripAndUpsert(t *testing.T) {
	ctx := context.Background()
	m := openTemp(t).Market()
	if err := m.EnsureSymbol(ctx, "AAPL"); err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC)
	mk := func(i int, c float64) market.Bar {
		return market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: start.Add(time.Duration(i) * 5 * time.Minute),
			Open: 10, High: 11, Low: 9, Close: c, Volume: 100, TradeCount: 3, VWAP: 10.2, Feed: market.FeedIEX}
	}
	if err := m.SaveBars(ctx, []market.Bar{mk(0, 10), mk(1, 10.5), mk(2, 10.7)}, start); err != nil {
		t.Fatal(err)
	}
	// Re-saving updates in place rather than duplicating.
	if err := m.SaveBars(ctx, []market.Bar{mk(1, 10.6)}, start); err != nil {
		t.Fatal(err)
	}
	got, err := m.Bars(ctx, "AAPL", "5Min", market.FeedIEX, start, start.Add(10*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].Close != 10.6 || !got[0].Start.Equal(start) {
		t.Fatalf("got %+v", got)
	}
	latest, ok, err := m.LatestBarStart(ctx, "AAPL", "5Min", market.FeedIEX)
	if err != nil || !ok || !latest.Equal(start.Add(10*time.Minute)) {
		t.Fatalf("latest %v %v %v", latest, ok, err)
	}
	if _, ok, _ := m.LatestBarStart(ctx, "AAPL", "1Min", market.FeedIEX); ok {
		t.Error("no 1Min bars expected")
	}
}

func TestMarketStoreBarRequiresSymbol(t *testing.T) {
	m := openTemp(t).Market()
	b := market.Bar{Symbol: "NOPE", Timeframe: "5Min", Start: time.Now(), Open: 1, High: 1, Low: 1, Close: 1, Feed: market.FeedIEX}
	if err := m.SaveBars(context.Background(), []market.Bar{b}, time.Now()); err == nil {
		t.Fatal("foreign key on symbols should reject unknown symbol")
	}
}

func TestMarketStoreQuotes(t *testing.T) {
	ctx := context.Background()
	m := openTemp(t).Market()
	m.EnsureSymbol(ctx, "AAPL")
	t0 := time.Date(2026, 12, 18, 20, 59, 59, 912_000_000, time.UTC)
	for i, bid := range []float64{10, 10.1} {
		q := market.Quote{Symbol: "AAPL", Time: t0.Add(time.Duration(i) * time.Second), BidPrice: bid, AskPrice: bid + 0.02, BidSize: 1, AskSize: 2, Feed: market.FeedIEX}
		if err := m.SaveQuote(ctx, q, t0); err != nil {
			t.Fatal(err)
		}
		if err := m.SaveQuote(ctx, q, t0); err != nil { // duplicate is ignored
			t.Fatal(err)
		}
	}
	q, ok, err := m.LatestQuote(ctx, "AAPL", market.FeedIEX)
	if err != nil || !ok || q.BidPrice != 10.1 || !q.Time.Equal(t0.Add(time.Second)) || q.Conditions == nil {
		t.Fatalf("%+v %v %v", q, ok, err)
	}
	if _, ok, _ := m.LatestQuote(ctx, "MSFT", market.FeedIEX); ok {
		t.Error("no MSFT quote expected")
	}
}

func TestMarketStoreCalendarCoverage(t *testing.T) {
	ctx := context.Background()
	m := openTemp(t).Market()
	s1 := market.Session{Date: "2026-11-25", Open: time.Date(2026, 11, 25, 14, 30, 0, 0, time.UTC), Close: time.Date(2026, 11, 25, 21, 0, 0, 0, time.UTC)}
	s2 := market.Session{Date: "2026-11-27", Open: time.Date(2026, 11, 27, 14, 30, 0, 0, time.UTC), Close: time.Date(2026, 11, 27, 18, 0, 0, 0, time.UTC), EarlyClose: true}
	if err := m.ReplaceSessions(ctx, "2026-11-25", "2026-11-26", []market.Session{s1}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := m.ReplaceSessions(ctx, "2026-11-27", "2026-11-30", []market.Session{s2}, time.Now()); err != nil {
		t.Fatal(err)
	}
	cal, err := m.LoadCalendar(ctx, "2026-11-20", "2026-12-05")
	if err != nil {
		t.Fatal(err)
	}
	// Adjacent ranges merge into one covered span.
	if cal.CoveredFrom != "2026-11-25" || cal.CoveredTo != "2026-11-30" {
		t.Errorf("covered %s..%s", cal.CoveredFrom, cal.CoveredTo)
	}
	if !cal.Covers("2026-11-26") || cal.Covers("2026-12-01") {
		t.Error("coverage wrong")
	}
	if s, ok := cal.SessionOn("2026-11-27"); !ok || !s.EarlyClose {
		t.Errorf("early close lost: %+v", s)
	}
	// Replacing a range drops sessions no longer reported.
	if err := m.ReplaceSessions(ctx, "2026-11-25", "2026-11-26", nil, time.Now()); err != nil {
		t.Fatal(err)
	}
	cal, _ = m.LoadCalendar(ctx, "2026-11-20", "2026-12-05")
	if _, ok := cal.SessionOn("2026-11-25"); ok {
		t.Error("stale session not replaced")
	}
}

func TestMergeDateRanges(t *testing.T) {
	got := mergeDateRanges([][2]string{{"2026-01-01", "2026-01-05"}, {"2026-01-06", "2026-01-10"}, {"2026-01-12", "2026-01-15"}})
	if len(got) != 2 || got[0] != [2]string{"2026-01-01", "2026-01-10"} {
		t.Errorf("%v", got)
	}
}

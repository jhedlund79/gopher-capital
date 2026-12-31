package market_test

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

type fakeProvider struct {
	mu           sync.Mutex
	quoteCalls   int
	sessions     []market.Session
	bars         []market.Bar
	quotes       map[string]market.Quote
	barRequests  []market.BarsRequest
	calendarHits int
	failAsset    bool
	refuseSIP    bool
	wholeOnly    bool
}

func (f *fakeProvider) Name() string { return "fake" }
func (f *fakeProvider) Bars(_ context.Context, r market.BarsRequest) (map[string][]market.Bar, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.barRequests = append(f.barRequests, r)
	if f.refuseSIP && r.Feed == market.FeedSIP {
		return nil, fmt.Errorf("fake: %w", market.ErrNotPermitted)
	}
	out := map[string][]market.Bar{}
	for _, b := range f.bars {
		if !b.Start.Before(r.Start) && !b.Start.After(r.End) {
			if r.Feed != "" {
				b.Feed = r.Feed
			}
			out[b.Symbol] = append(out[b.Symbol], b)
		}
	}
	return out, nil
}
func (f *fakeProvider) LatestQuotes(context.Context, []string, market.Feed) (map[string]market.Quote, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.quoteCalls++
	return f.quotes, nil
}
func (f *fakeProvider) Asset(_ context.Context, s string) (market.Asset, error) {
	if f.failAsset {
		return market.Asset{}, errors.New("not found")
	}
	return market.Asset{Symbol: s, Name: s + " Inc", Exchange: "NASDAQ", Class: "us_equity", Status: "active", Tradable: true, NotFractionable: f.wholeOnly}, nil
}
func (f *fakeProvider) Calendar(context.Context, time.Time, time.Time) ([]market.Session, error) {
	f.calendarHits++
	return f.sessions, nil
}

var session = market.Session{Date: "2026-12-18",
	Open: time.Date(2026, 12, 18, 14, 30, 0, 0, time.UTC), Close: time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)}

func bars(n int) []market.Bar {
	var out []market.Bar
	for i := range n {
		out = append(out, market.Bar{Symbol: "AAPL", Timeframe: "5Min", Start: session.Open.Add(time.Duration(i) * 5 * time.Minute),
			Open: 10, High: 11, Low: 9, Close: 10.5, Volume: 100, TradeCount: 4, VWAP: 10.3, Feed: market.FeedIEX})
	}
	return out
}

func newService(t *testing.T, p *fakeProvider, now *time.Time) *market.Service {
	t.Helper()
	db, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return market.NewService(p, db.Market(), market.ServiceConfig{Now: func() time.Time { return *now }})
}

func TestSyncBarsIsIncrementalAndSkipsFormingBars(t *testing.T) {
	ctx := context.Background()
	now := session.Open.Add(32 * time.Minute) // 6 complete bars, 7th forming
	p := &fakeProvider{sessions: []market.Session{session}, bars: bars(7)}
	svc := newService(t, p, &now)

	res := svc.SyncBars(ctx, []string{"AAPL"}, "5Min", 24*time.Hour)
	if res[0].Error != "" || res[0].Fetched != 7 || res[0].Stored != 6 || res[0].Skipped != 1 {
		t.Fatalf("first sync %+v", res[0])
	}

	now = session.Open.Add(41 * time.Minute)
	p.bars = bars(9)
	res = svc.SyncBars(ctx, []string{"AAPL"}, "5Min", 24*time.Hour)
	// Second request starts right after the newest stored bar (index 5 → +30m).
	if got := p.barRequests[1].Start; !got.Equal(session.Open.Add(30 * time.Minute)) {
		t.Errorf("incremental start = %v", got)
	}
	if res[0].Stored != 2 || res[0].Skipped != 1 {
		t.Errorf("second sync %+v", res[0])
	}

	if _, err := svc.SyncCalendar(ctx, now.AddDate(0, 0, -1), now.AddDate(0, 0, 1)); err != nil {
		t.Fatal(err)
	}
	rep, stored, err := svc.SessionReport(ctx, "AAPL", "5Min", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(stored) != 8 || rep.Present != 8 || rep.Expected != 8 || !rep.Usable {
		t.Errorf("report %+v (%d bars)", rep, len(stored))
	}
}

func TestSyncBarsRejectsInvalidBars(t *testing.T) {
	now := session.Close.Add(time.Hour)
	bs := bars(3)
	bs[1].High = 1 // below open/close
	p := &fakeProvider{bars: bs}
	svc := newService(t, p, &now)
	res := svc.SyncBars(context.Background(), []string{"AAPL"}, "5Min", 24*time.Hour)
	if res[0].Stored != 2 || len(res[0].Invalid) != 1 {
		t.Errorf("%+v", res[0])
	}
}

func TestCalendarFetchesOnceThenCaches(t *testing.T) {
	ctx := context.Background()
	now := session.Open.Add(time.Hour)
	p := &fakeProvider{sessions: []market.Session{session}}
	svc := newService(t, p, &now)
	for range 3 {
		cal, err := svc.Calendar(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !cal.IsOpen(now) {
			t.Fatal("should be open")
		}
	}
	if p.calendarHits != 1 {
		t.Errorf("calendar fetched %d times", p.calendarHits)
	}
}

func TestRefreshQuotesValidates(t *testing.T) {
	now := session.Open.Add(time.Hour)
	p := &fakeProvider{quotes: map[string]market.Quote{
		"AAPL": {Symbol: "AAPL", Time: now.Add(-time.Second), BidPrice: 10, AskPrice: 10.01, Feed: market.FeedIEX},
		"MSFT": {Symbol: "MSFT", Time: now.Add(-10 * time.Minute), BidPrice: 400, AskPrice: 400.5, Feed: market.FeedIEX},
	}}
	svc := newService(t, p, &now)
	got, err := svc.RefreshQuotes(context.Background(), []string{"AAPL", "MSFT"})
	if err != nil {
		t.Fatal(err)
	}
	if !got["AAPL"].Usable || got["MSFT"].Usable {
		t.Errorf("%+v", got)
	}
}

func TestSyncSymbolsNotesWholeSharesOnly(t *testing.T) {
	now := time.Now()
	p := &fakeProvider{}
	svc := newService(t, p, &now)
	for _, want := range []bool{false, true, false} {
		p.wholeOnly = want
		svc.SyncSymbols(context.Background(), []string{"KORU"})
		if got := svc.WholeSharesOnly("KORU"); got != want {
			t.Errorf("got %v, want %v", got, want)
		}
	}
}

func TestSyncSymbolsReportsErrors(t *testing.T) {
	now := time.Now()
	svc := newService(t, &fakeProvider{failAsset: true}, &now)
	res := svc.SyncSymbols(context.Background(), []string{"ZZZZ"})
	if res[0].Error == "" {
		t.Error("expected error")
	}
}

func TestPollerBackfillsThenPollsWhileOpen(t *testing.T) {
	now := session.Open.Add(time.Hour)
	p := &fakeProvider{sessions: []market.Session{session}, bars: bars(12), quotes: map[string]market.Quote{}}
	svc := newService(t, p, &now)
	poller := market.NewPoller(svc, market.SyncRequest{Symbols: []string{"AAPL"}, Timeframe: "5Min", Lookback: 24 * time.Hour}, 10*time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { poller.Run(ctx); close(done) }()
	deadline := time.After(2 * time.Second)
	calls := func() int { p.mu.Lock(); defer p.mu.Unlock(); return p.quoteCalls }
	for calls() < 3 { // startup backfill + at least two polls
		select {
		case <-deadline:
			t.Fatalf("only %d syncs", calls())
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done
	if last := poller.Last(); last == nil || !last.OK {
		t.Fatalf("last report %+v", last)
	}
}

func TestPollerIdleWhenClosed(t *testing.T) {
	now := session.Close.Add(3 * time.Hour)
	p := &fakeProvider{sessions: []market.Session{session}, quotes: map[string]market.Quote{}}
	svc := newService(t, p, &now)
	poller := market.NewPoller(svc, market.SyncRequest{Symbols: []string{"AAPL"}, Timeframe: "5Min", Lookback: time.Hour}, 5*time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	poller.Run(ctx)
	if p.quoteCalls != 1 { // the startup backfill only
		t.Errorf("syncs while closed: %d", p.quoteCalls)
	}
}

func newHistoryService(t *testing.T, p *fakeProvider, now *time.Time) *market.Service {
	t.Helper()
	db, err := storage.Open(context.Background(), filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return market.NewService(p, db.Market(), market.ServiceConfig{Feed: market.FeedIEX, HistoryFeed: market.FeedSIP, Now: func() time.Time { return *now }})
}

func TestBackfillHistoryUsesSIPAndStopsBeforeTheDelay(t *testing.T) {
	ctx := context.Background()
	now := session.Open.Add(60 * time.Minute)
	p := &fakeProvider{bars: bars(12)}
	svc := newHistoryService(t, p, &now)
	rep := svc.BackfillHistory(ctx, []string{"AAPL"}, "5Min", session.Open, session.Close)
	if rep.Feed != market.FeedSIP || rep.Note != "" || rep.Results[0].Error != "" {
		t.Fatalf("report %+v", rep)
	}
	if end := p.barRequests[0].End; !end.Equal(now.Add(-16 * time.Minute)) {
		t.Errorf("SIP request should end 16 min before now, got %v", end)
	}
	sip, _ := svc.StoredBarsFeed(ctx, market.FeedSIP, "AAPL", "5Min", session.Open, session.Close)
	iex, _ := svc.StoredBarsFeed(ctx, market.FeedIEX, "AAPL", "5Min", session.Open, session.Close)
	if len(sip) == 0 || len(iex) != 0 {
		t.Errorf("stored sip=%d iex=%d", len(sip), len(iex))
	}
	if len(svc.Limitations()) != 3 || svc.HistoryFeed() != market.FeedSIP {
		t.Errorf("live feed limitations should stay IEX: %v", svc.Limitations())
	}
}

func TestBackfillHistoryFallsBackToIEXWhenSIPRefused(t *testing.T) {
	ctx := context.Background()
	now := session.Close.Add(time.Hour)
	p := &fakeProvider{bars: bars(12), refuseSIP: true}
	svc := newHistoryService(t, p, &now)
	rep := svc.BackfillHistory(ctx, []string{"AAPL"}, "5Min", session.Open, session.Close)
	if rep.Feed != market.FeedIEX || rep.Note == "" || rep.Results[0].Error != "" || rep.Results[0].Stored != 12 {
		t.Fatalf("report %+v", rep)
	}
	if got := market.FeedLimitations(market.FeedSIP); len(got) != 1 {
		t.Errorf("SIP limitations %v", got)
	}
}

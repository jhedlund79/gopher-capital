package scanner

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/strategy"
)

type fakeMarket struct {
	sessions []market.Session
	bars     []market.Bar
	now      time.Time
}

func (f *fakeMarket) CachedCalendar(context.Context) (*market.Calendar, error) {
	return market.NewCalendar(f.sessions, f.sessions[0].Date, f.sessions[len(f.sessions)-1].Date), nil
}
func (f *fakeMarket) StoredBars(_ context.Context, sym string, _ market.Timeframe, from, to time.Time) ([]market.Bar, error) {
	var out []market.Bar
	for _, b := range f.bars {
		if b.Symbol == sym && !b.Start.Before(from) && b.Start.Before(to) {
			out = append(out, b)
		}
	}
	return out, nil
}
func (f *fakeMarket) Feed() market.Feed                         { return market.FeedIEX }
func (f *fakeMarket) Now() time.Time                            { return f.now }
func (f *fakeMarket) ValidationConfig() market.ValidationConfig { return market.ValidationConfig{} }

type fakeStore struct{ uids map[string]bool }

func (f *fakeStore) SaveSignal(_ context.Context, s strategy.Signal) (bool, error) {
	if f.uids[s.UID] {
		return false, nil
	}
	f.uids[s.UID] = true
	return true, nil
}

// 10 quiet sessions then a choppy uptrend on 3x volume for 12 bars.
func setup() *fakeMarket {
	f := &fakeMarket{}
	start := time.Date(2026, 11, 30, 14, 30, 0, 0, time.UTC)
	for d := range 11 {
		open := start.AddDate(0, 0, d)
		f.sessions = append(f.sessions, market.Session{Date: market.ExchangeDate(open), Open: open, Close: open.Add(390 * time.Minute)})
		n, prev := 78, 100.0
		if d == 10 {
			n = 12
		}
		steps := []float64{0.2, -0.1, 0.15, -0.08}
		for i := range n {
			c, v := 100+0.05*float64(i%2), int64(1000)
			if d == 10 {
				c, v = prev+steps[i%4], 3000
			}
			hi, lo := max(c, prev)+0.05, min(c, prev)-0.05
			f.bars = append(f.bars, market.Bar{Symbol: "TEST", Timeframe: "5Min", Start: open.Add(time.Duration(i) * 5 * time.Minute),
				Open: prev, High: hi, Low: lo, Close: c, Volume: v, TradeCount: 10, VWAP: (hi + lo + c) / 3, Feed: market.FeedIEX})
			prev = c
		}
	}
	last := f.sessions[10]
	f.now = last.Open.Add(60*time.Minute + 5*time.Second)
	return f
}

func newScanner(t *testing.T, f *fakeMarket, st *fakeStore) *Scanner {
	t.Helper()
	m, err := strategy.NewMomentum(strategy.DefaultMomentumParams())
	if err != nil {
		t.Fatal(err)
	}
	return New(f, st, func() []strategy.Strategy { return []strategy.Strategy{m} }, Config{Timeframe: "5Min"})
}

func TestLiveScanRecordsSignalOnce(t *testing.T) {
	f, st := setup(), &fakeStore{uids: map[string]bool{}}
	sc := newScanner(t, f, st)
	r := sc.Run(context.Background(), []string{"TEST"})
	if !r.Live || r.Error != "" || len(r.Symbols) != 1 {
		t.Fatalf("%+v", r)
	}
	s := r.Symbols[0]
	if s.Skipped != "" || s.Signal == nil || !s.NewSignal || s.Signal.Action != strategy.ActionEnterLong {
		t.Fatalf("%+v %+v", s, s.Evaluation)
	}
	again := sc.Run(context.Background(), []string{"TEST"})
	if again.Symbols[0].NewSignal {
		t.Error("re-scanning the same bar must not create a new signal")
	}
	if sc.Last() == nil || sc.Last().RanAt != again.RanAt {
		t.Error("Last not updated")
	}
}

func TestClosedMarketScanIsInformational(t *testing.T) {
	f, st := setup(), &fakeStore{uids: map[string]bool{}}
	f.now = f.sessions[10].Close.Add(2 * time.Hour)
	r := newScanner(t, f, st).Run(context.Background(), []string{"TEST"})
	if r.Live || len(st.uids) != 0 {
		t.Errorf("closed market recorded signals: %+v", r)
	}
}

func TestStaleDataIsSkipped(t *testing.T) {
	f, st := setup(), &fakeStore{uids: map[string]bool{}}
	f.now = f.sessions[10].Open.Add(3 * time.Hour) // newest bar is 2h old
	r := newScanner(t, f, st).Run(context.Background(), []string{"TEST"})
	if s := r.Symbols[0]; s.Skipped == "" || s.Signal != nil {
		t.Errorf("stale data not skipped: %+v", s)
	}
}

func TestScanEvaluatesEachEnabledStrategy(t *testing.T) {
	f, st := setup(), &fakeStore{uids: map[string]bool{}}
	m, _ := strategy.NewMomentum(strategy.DefaultMomentumParams())
	o, _ := strategy.NewORB(strategy.DefaultORBParams())
	sc := New(f, st, func() []strategy.Strategy { return []strategy.Strategy{m, o} }, Config{Timeframe: "5Min"})
	r := sc.Run(context.Background(), []string{"TEST"})
	if len(r.Symbols) != 2 || len(r.Strategies) != 2 || r.StrategyID != strategy.MomentumID {
		t.Fatalf("%+v", r)
	}
	for i, id := range []string{strategy.MomentumID, strategy.ORBID} {
		s := r.Symbols[i]
		if s.StrategyID != id || s.Symbol != "TEST" || s.Evaluation == nil {
			t.Fatalf("row %d: %+v", i, s)
		}
		if s.Signal != nil && s.Signal.StrategyID != id {
			t.Errorf("signal tagged %q on %s row", s.Signal.StrategyID, id)
		}
	}
}

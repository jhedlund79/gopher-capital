package invest

import (
	"context"
	"strings"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

func has(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("got %v, want %q", err, want)
	}
}

// step is from until day k and to afterwards; day 20 is 2026-02-02.
func step(k0 int, from, to float64) func(int) float64 {
	return func(k int) float64 {
		if k >= k0 {
			return to
		}
		return from
	}
}

func TestBuyNow(t *testing.T) {
	ctx := context.Background()
	// AAA closed at 50, trades at 40 during the day and closes at 60.
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, step(20, 500, 510)), "AAA": bars("AAA", 80, step(20, 50, 60)), "BBB": bars("BBB", 80, flat(20))})
	f.quotes = map[string]float64{"SPY": 505, "AAA": 48}
	if _, err := s.CreateNow(ctx, "Now", 1_000_000, []Target{{"AAA", 5000}}, "yearly", 0); err != nil {
		t.Fatal(err)
	}
	p := s.View().Portfolios[0]
	if !s.View().MarketOpen || len(p.Orders) != 0 || p.Cash != 500_000 || p.position("AAA").Value != 499_500 || p.Stats.Value != 999_500 ||
		p.Trades[0].Date != "2026-02-02" || p.Trades[0].Price != 48 || p.Trades[0].Reason != "start" || p.Rebalance != "yearly" {
		t.Fatalf("not bought right away: %+v", p)
	}
	// A second purchase the same day, by hand.
	f.quotes["AAA"] = 50
	for range 2 { // the second is a repeat and buys nothing
		if err := s.BuyNow(ctx, p.ID, "aaa", 100_000, "r1"); err != nil {
			t.Fatal(err)
		}
	}
	has(t, s.BuyNow(ctx, p.ID, "AAA", 500_000, ""), "only $4000.00 is free")
	has(t, s.BuyNow(ctx, p.ID, "BBB", 1_000, ""), "no reliable current price for BBB")
	has(t, s.BuyNow(ctx, p.ID, "ZZZ", 1_000, ""), "no recent prices for ZZZ")
	f.quotes["AAA"] = 25
	has(t, s.BuyNow(ctx, p.ID, "AAA", 1_000, ""), "split")

	f.at("2026-02-02", 18)
	has(t, s.BuyNow(ctx, p.ID, "AAA", 1_000, ""), "market is closed")
	s = open(t, f)
	s.Tick(ctx)
	p = s.View().Portfolios[0]
	// 499,500 bought at 48 and 99,900 at 50, both now at 60.
	if got := p.position("AAA").Value; got != 744_256 {
		t.Fatalf("value at the close %d", got)
	}
	// SPY from 505 to 510.
	if p.Points[0].Date != "2026-02-02" || p.Points[0].Benchmark != 1_008_891 || p.Rebalance != "none" || p.position("AAA").Paid != 600_000 {
		t.Fatalf("after the close: %+v", p)
	}
	// The next day the money held is added to at the current price.
	f.at("2026-02-03", 11)
	f.quotes["AAA"] = 66
	if err := s.BuyNow(ctx, p.ID, "AAA", 100_000, ""); err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-03", 18)
	s.Tick(ctx)
	if got := s.View().Portfolios[0].position("AAA").Value; got != 744_256+90_818 {
		t.Fatalf("value after adding %d", got)
	}
}

func TestFillWaitingNow(t *testing.T) {
	ctx := context.Background()
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, flat(50)), "BBB": bars("BBB", 80, flat(20))})
	f.at("2026-02-01", 12) // Sunday
	if s.View().MarketOpen {
		t.Fatal("open on a Sunday")
	}
	p, err := s.Create(ctx, "Waiting", 100_000, []Target{{"AAA", 5000}, {"BBB", 5000}}, "none", 30)
	if err != nil {
		t.Fatal(err)
	}
	has(t, s.FillNow(ctx, p.ID), "market is closed")
	f.at("2026-02-02", 11)
	f.quotes = map[string]float64{"SPY": 500, "AAA": 50}
	if err := s.FillNow(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if p = s.View().Portfolios[0]; len(p.Positions) != 1 || len(p.Orders) != 1 || p.Orders[0].Symbol != "BBB" {
		t.Fatalf("BBB has no price now and must wait: %+v", p)
	}
	has(t, s.FillNow(ctx, p.ID), "BBB")
	f.at("2026-02-02", 18)
	s.Tick(ctx)
	if p = s.View().Portfolios[0]; len(p.Positions) != 2 || len(p.Orders) != 0 || p.Cash != 0 || len(p.Trades) != 2 {
		t.Fatalf("after the close: %+v", p)
	}
	has(t, s.FillNow(ctx, p.ID), "no purchase is waiting")
}

// The app was off since the purchase two days ago: those days are booked first.
func TestBuyNowCatchesUp(t *testing.T) {
	ctx := context.Background()
	s, f := setup(t, map[string][]market.Bar{"SPY": bars("SPY", 80, flat(500)), "AAA": bars("AAA", 80, step(21, 50, 55))})
	p, err := s.Create(ctx, "Late", 100_000, []Target{{"AAA", 5000}}, "none", 0)
	if err != nil {
		t.Fatal(err)
	}
	f.at("2026-02-04", 11)
	f.quotes = map[string]float64{"SPY": 500, "AAA": 55}
	if err := s.BuyNow(ctx, p.ID, "AAA", 10_000, ""); err != nil {
		t.Fatal(err)
	}
	if p = s.View().Portfolios[0]; p.LastDate != "2026-02-03" || p.position("AAA").Value != 54_945+9_990 {
		t.Fatalf("%+v", p)
	}
}

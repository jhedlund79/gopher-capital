package calibration

import (
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/broker"
	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

func fill(side broker.Side, px money.Cents, bid, ask float64) broker.Fill {
	return broker.Fill{Side: side, Price: px, Bid: bid, Ask: ask, Qty: money.ShareUnit, PriceSource: "alpaca_paper"}
}

func TestSlippageBps(t *testing.T) {
	if b, ok := SlippageBps(fill(broker.Buy, 10010, 99.9, 100)); !ok || b < 9.99 || b > 10.01 {
		t.Fatalf("buy 1 bp worse x10: %v %v", b, ok)
	}
	if b, ok := SlippageBps(fill(broker.Sell, 9980, 100, 100.1)); !ok || b < 19.99 || b > 20.01 {
		t.Fatalf("sell: %v %v", b, ok)
	}
	if b, _ := SlippageBps(fill(broker.Buy, 9990, 99.9, 100)); b >= 0 {
		t.Fatalf("price improvement should be negative: %v", b)
	}
	if _, ok := SlippageBps(fill(broker.Buy, 10000, 0, 100)); ok {
		t.Fatal("missing bid must be skipped")
	}
	if _, ok := SlippageBps(fill(broker.Buy, 10000, 101, 100)); ok {
		t.Fatal("crossed quote must be skipped")
	}
}

func TestComputeInsufficient(t *testing.T) {
	r := Compute([]broker.Fill{fill(broker.Buy, 10010, 99.9, 100)}, 5, time.Time{}, time.Now())
	if r.Status != StatusInsufficient || r.RecommendedBps != 0 || r.Buy.N != 1 {
		t.Fatalf("%+v", r)
	}
	if Effective(5, r) != 5 {
		t.Fatal("no data must keep the configured value")
	}
}

func TestComputeRecommends(t *testing.T) {
	var fs []broker.Fill
	for i := 0; i < 40; i++ {
		// buys 0..19 cents over a $100 ask = 0..19 bps
		fs = append(fs, fill(broker.Buy, money.Cents(10000+i%20), 99.95, 100))
	}
	r := Compute(fs, 5, time.Time{}, time.Now())
	if r.Status != StatusOptimistic {
		t.Fatalf("status %s", r.Status)
	}
	if r.RecommendedBps != 15 { // p75 of 0..19 (each twice) = 14.25 -> 15
		t.Fatalf("recommended %v (p75 %v)", r.RecommendedBps, r.All.P75Bps)
	}
	if Effective(5, r) != 15 || Effective(20, Compute(fs, 20, time.Time{}, time.Now())) != 20 {
		t.Fatal("effective must only raise")
	}
	if r.Buy.SpreadBps < 4.9 || r.Buy.SpreadBps > 5.1 {
		t.Fatalf("spread %v", r.Buy.SpreadBps)
	}
}

func TestComputeCapsOutliers(t *testing.T) {
	var fs []broker.Fill
	for i := 0; i < 40; i++ {
		fs = append(fs, fill(broker.Sell, 9000, 100, 100.01)) // 1000 bps: stale quote
	}
	if r := Compute(fs, 5, time.Time{}, time.Now()); r.RecommendedBps != MaxRecommendedBps {
		t.Fatalf("cap: %v", r.RecommendedBps)
	}
}

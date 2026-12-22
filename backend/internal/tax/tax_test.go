package tax

import (
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

func day(d int, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, time.UTC) }

func tr(id int64, sym string, sh int64, open, close time.Time, entry float64, net money.Cents) broker.Trade {
	return broker.Trade{ID: id, Symbol: sym, Qty: money.WholeShares(sh), OpenedAt: open, ClosedAt: close, EntryPrice: entry, NetPnL: net}
}

func TestReportWashSales(t *testing.T) {
	trades := []broker.Trade{
		tr(1, "AAPL", 2, day(1, 15), day(1, 19), 100, -500), // loss; 1 of 2 shares rebought day 3 → half disallowed
		tr(2, "AAPL", 1, day(3, 15), day(3, 19), 101, 300),  // gain
		tr(3, "MSFT", 1, day(2, 15), day(2, 19), 400, -200), // loss, no repurchase
		tr(4, "SPY", 2, day(4, 15), day(4, 19), 500, -1000), // loss; 1 share rebought → half disallowed
		tr(5, "SPY", 1, day(5, 15), day(5, 19), 499, 50),
		tr(6, "XYZ", 1, time.Date(2025, 12, 30, 15, 0, 0, 0, time.UTC), time.Date(2025, 12, 30, 19, 0, 0, 0, time.UTC), 10, -100), // last year
	}
	rows, sum := Report(trades, 2026, time.UTC)
	if len(rows) != 5 || sum.Sales != 5 {
		t.Fatalf("rows %d", len(rows))
	}
	if rows[0].TradeID != 1 || rows[0].Basis != 20000 || rows[0].Proceeds != 19500 || rows[0].Gain != -500 {
		t.Fatalf("row0 %+v", rows[0])
	}
	if rows[0].WashDisallowed != 250 || len(rows[0].WashTradeIDs) != 1 || rows[0].WashTradeIDs[0] != 2 {
		t.Fatalf("wash %+v", rows[0])
	}
	if rows[1].TradeID != 3 || rows[1].WashDisallowed != 0 {
		t.Fatalf("msft %+v", rows[1])
	}
	if rows[3].TradeID != 4 || rows[3].WashDisallowed != 500 {
		t.Fatalf("spy partial %+v", rows[3])
	}
	if sum.Gain != -500+300-200-1000+50 || sum.WashSales != 2 || sum.WashDisallowed != 750 {
		t.Fatalf("summary %+v", sum)
	}
	if sum.ShortTermGain != sum.Gain+sum.WashDisallowed || sum.LongTermGain != 0 {
		t.Fatalf("terms %+v", sum)
	}
	// A loss repurchased across the year boundary still counts.
	cross := []broker.Trade{
		tr(1, "QQQ", 1, time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC), time.Date(2026, 12, 30, 19, 0, 0, 0, time.UTC), 500, -300),
		tr(2, "QQQ", 1, time.Date(2027, 1, 5, 15, 0, 0, 0, time.UTC), time.Date(2027, 1, 5, 19, 0, 0, 0, time.UTC), 495, 100),
	}
	if rows, _ := Report(cross, 2026, time.UTC); len(rows) != 1 || rows[0].WashDisallowed != 300 {
		t.Fatalf("cross-year %+v", rows)
	}
	// Outside 30 days: no wash.
	far := []broker.Trade{tr(1, "QQQ", 1, day(1, 15), day(1, 19), 500, -300),
		tr(2, "QQQ", 1, day(1, 15).Add(40*24*time.Hour), day(1, 19).Add(40*24*time.Hour), 495, 100)}
	if rows, _ := Report(far, 2026, time.UTC); rows[0].WashDisallowed != 0 {
		t.Fatalf("far %+v", rows[0])
	}
}

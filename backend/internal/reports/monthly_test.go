package reports

import (
	"strings"
	"testing"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
)

func TestHoldingsMonth(t *testing.T) {
	pts := []ValuePoint{{"2026-11-28", 110_000, 100_000}, {"2026-12-01", 104_500, 101_000}, {"2026-12-31", 121_000, 99_000}, {"2027-01-04", 1, 1}}
	m := HoldingsMonth("X", pts, 100_000, "2026-12")
	if m == nil || m.From != "2026-12-01" || m.To != "2026-12-31" || m.Value != 121_000 || signedPct(m.Return) != "+10.0%" || signedPct(m.Benchmark) != "-1.0%" {
		t.Fatalf("december %+v", m)
	}
	if m := HoldingsMonth("X", pts, 100_000, "2026-11"); signedPct(m.Return) != "+10.0%" {
		t.Fatalf("first month starts from the capital: %+v", m)
	}
	if HoldingsMonth("X", pts, 100_000, "2026-10") != nil {
		t.Fatal("a month without values")
	}
}

func TestComposeFitsAnAlert(t *testing.T) {
	spy := 0.0123
	m := Monthly{Month: "2026-12", Complete: true,
		Trading:  &MonthTrading{PnL: -123_456, Return: -0.0004, Trades: 1234, Wins: 567, DataCost: 9_900, Benchmark: &spy},
		Longterm: &MonthHoldings{Name: "Long-term picks", Return: 0.1, Benchmark: 0.05, Value: money.Cents(100_000_000)},
		Daily:    &MonthHoldings{Name: "Daily strategy (Strongest funds)", Return: 0.1, Benchmark: 0.05, Value: money.Cents(100_000_000)}}
	if !m.Compose() || m.Title != "December 2026 report" {
		t.Fatalf("%+v", m)
	}
	if len(m.Text) > 500 || !strings.Contains(m.Text, "-$1234.56 (+0.0%)") || !strings.Contains(m.Text, "After $99.00 of market data: -$1333.56") {
		t.Fatalf("%d bytes: %s", len(m.Text), m.Text)
	}
	empty := Monthly{Month: "2026-12"}
	if empty.Compose() {
		t.Fatal("composed an empty report")
	}
}

package reports

import (
	"context"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

type curveData struct {
	profitData
	snaps []simulation.Snapshot
}

func (d curveData) Snapshots(context.Context, string, time.Time, int) ([]simulation.Snapshot, error) {
	return d.snaps, nil
}

func TestRunCurve(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 0, 0, 0, market.Exchange) }
	end := at(28, 15)
	d := curveData{profitData: profitData{
		sessions: []simulation.Session{{ID: "a", Status: simulation.StatusCompleted, Feed: "iex", StartedAt: at(23, 12), EndedAt: &end}},
		trades:   map[string][]broker.Trade{},
		bars: []market.Bar{{Start: at(23, 11), Open: 300, Close: 400}, {Start: at(23, 13), Open: 500, Close: 505}, {Start: at(23, 15), Open: 505, Close: 510},
			{Start: at(24, 12), Open: 510, Close: 515}, {Start: at(28, 14), Open: 515, Close: 520}},
	}, snaps: []simulation.Snapshot{{TakenAt: at(23, 15), Equity: 100_500}, {TakenAt: at(24, 12), Equity: 99_000}, {TakenAt: at(26, 12), Equity: 99_000}, {TakenAt: at(28, 14), Equity: 101_000}}}
	s := New(d, nil, nil, "5Min")
	s.SetMonthlyDataCost(9900)
	c, err := s.RunCurve(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	// From the first price of the run; Saturday the 26th has no trading.
	want := []ValuePoint{{"2026-12-23", 100_500, 102_000}, {"2026-12-24", 99_000, 103_000}, {"2026-12-28", 101_000, 104_000}}
	if len(c.Points) != 3 || c.Points[0] != want[0] || c.Points[1] != want[1] || c.Points[2] != want[2] {
		t.Fatalf("%+v", c.Points)
	}
	// The whole cost matches the profit check: 5.125 days of $99 a month.
	if c.DataCost[2] != 1667 || c.DataCost[0] >= c.DataCost[1] {
		t.Errorf("data cost %v", c.DataCost)
	}
	d.bars = nil
	s = New(d, nil, nil, "5Min")
	if c, err = s.RunCurve(context.Background(), "a"); err != nil || len(c.Points) != 4 || c.Points[0].Benchmark != 0 {
		t.Fatalf("without prices: %+v %v", c, err)
	}
}

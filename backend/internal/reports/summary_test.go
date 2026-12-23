package reports

import (
	"strings"
	"testing"
)

func TestDaySummaryText(t *testing.T) {
	pts := []ValuePoint{{Date: "2026-12-22", Value: 100000, Benchmark: 0}, {Date: "2026-12-23", Value: 99000, Benchmark: 1}}
	if _, ok := BenchmarkDay(pts, "2026-12-23"); ok {
		t.Error("a benchmark day without the day before")
	}
	d := DaySummary{Date: "2026-12-23", RealMoney: true, Running: []Running{FromPoints("A", pts, 110000), FromPoints("B", nil, 100000)}}
	want := "A: -1.0% today, -10.0% total, $990.00\nB: +0.0% total, $1000.00, no closing value yet\nReal money is on for the trading run."
	if got := d.Text(); got != want {
		t.Errorf("got\n%s", got)
	}
	for range 30 {
		d.Running = append(d.Running, d.Running[0])
	}
	if got := d.Text(); len(got) > summaryMax || !strings.Contains(got, " more in the app\nReal money") {
		t.Errorf("%d bytes:\n%s", len(got), got)
	}
}

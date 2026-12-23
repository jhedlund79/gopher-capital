package reports

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// summaryMax keeps the text inside what an alert may hold (500 bytes), so a
// long list ends with a count instead of half a line.
const summaryMax = 480

// Running is one strategy in the daily summary (D-076).
type Running struct {
	Name   string
	Date   string      // day of Value, "" before the first one
	Value  money.Cents // at the close of Date
	Before money.Cents // at the close before it, or the capital on the first day
	Start  money.Cents // the starting capital
	Notes  []string    // e.g. trades of the day, "paused"
}

// FromPoints describes a paper portfolio by its daily values, oldest first.
func FromPoints(name string, pts []ValuePoint, capital money.Cents, notes ...string) Running {
	r := Running{Name: name, Value: capital, Before: capital, Start: capital, Notes: notes}
	if n := len(pts); n > 0 {
		r.Date, r.Value = pts[n-1].Date, pts[n-1].Value
		if n > 1 {
			r.Before = pts[n-2].Value
		}
	}
	return r
}

// BenchmarkDay is the benchmark's change on date, when the points have both
// that day and the one before.
func BenchmarkDay(pts []ValuePoint, date string) (float64, bool) {
	n := len(pts)
	if n < 2 || pts[n-1].Date != date || pts[n-2].Benchmark <= 0 {
		return 0, false
	}
	return change(pts[n-2].Benchmark, pts[n-1].Benchmark), true
}

func change(from, to money.Cents) float64 {
	if from <= 0 {
		return 0
	}
	return float64(to)/float64(from) - 1
}

func (r Running) line(date string) string {
	l := fmt.Sprintf("%s: %s total, %s", r.Name, signedPct(r.Total()), r.Value)
	if x, ok := r.Today(date); ok {
		l = fmt.Sprintf("%s: %s today, %s total, %s", r.Name, signedPct(x), signedPct(r.Total()), r.Value)
	}
	return strings.Join(append([]string{l}, r.Remarks(date)...), ", ")
}

// Remarks are the notes, after a word on a value that is not from date.
func (r Running) Remarks(date string) []string {
	switch r.Date {
	case date:
		return r.Notes
	case "":
		return append([]string{"no closing value yet"}, r.Notes...)
	}
	return append([]string{"at the " + shortDay(r.Date) + " close"}, r.Notes...)
}

func shortDay(date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return d.Format("Jan 2")
}

// DaySummary is the one message a trading day ends with: every running
// strategy, then the benchmark's day.
type DaySummary struct {
	Date      string
	Running   []Running
	SPY       *float64 // the benchmark's change on Date, nil when unknown
	RealMoney bool     // real money was on for the trading run
}

// Today is the strategy's change on date; false when its value is older.
func (r Running) Today(date string) (float64, bool) {
	return change(r.Before, r.Value), r.Date == date && date != ""
}

// Total is the change since the start.
func (r Running) Total() float64 { return change(r.Start, r.Value) }

// Title is the message's headline.
func (d DaySummary) Title() string { return "Daily summary, " + shortDay(d.Date) }

// Money says what kind of money the numbers are.
func (d DaySummary) Money() string {
	if d.RealMoney {
		return "Real money is on for the trading run."
	}
	return "Virtual money."
}

// Text is the message in words, a line for each strategy.
func (d DaySummary) Text() string {
	last := d.Money()
	if d.SPY != nil {
		last = fmt.Sprintf("SPY %s today. ", SignedPct(*d.SPY)) + last
	}
	lines := make([]string, len(d.Running))
	for i, r := range d.Running {
		lines[i] = r.line(d.Date)
	}
	for shown := len(lines); ; shown-- {
		out := slices.Clone(lines[:shown])
		if shown < len(lines) {
			out = append(out, fmt.Sprintf("%d more in the app", len(lines)-shown))
		}
		text := strings.Join(append(out, last), "\n")
		if len(text) <= summaryMax || shown == 0 {
			return text
		}
	}
}

// SignedPct writes a change as "+0.4%".
func SignedPct(x float64) string { return signedPct(x) }

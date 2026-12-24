package scoreboard

import (
	"math"
	"strings"
	"testing"
	"time"
)

func near(a, b, tol float64) bool { return math.Abs(a-b) <= tol }

// Values from the usual t tables.
func TestStudentT(t *testing.T) {
	for _, c := range []struct{ df, t95 float64 }{{5, 2.0150}, {19, 1.7291}, {30, 1.6973}, {500, 1.6479}} {
		if q := tQuantile(0.95, c.df); !near(q, c.t95, 1e-4) {
			t.Errorf("df %v: %v, want %v", c.df, q, c.t95)
		}
		if p := tTail(c.t95, c.df); !near(p, 0.05, 1e-4) {
			t.Errorf("df %v: tail %v", c.df, p)
		}
	}
	if p := tTail(0, 19); !near(p, 0.5, 1e-9) {
		t.Errorf("tail at 0: %v", p)
	}
}

// run makes n days in which the strategy gains edge ± swing on a benchmark
// that rises 0.1% a day.
func run(name string, n int, edge, swing float64) Entry {
	e := Entry{ID: name, Name: name, Kind: "portfolio", Status: "running", From: "2026-12-22", Capital: 1000}
	v, b, d := 1000.0, 1000.0, time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	for i := range n {
		b *= 1.001
		v *= 1.001 * math.Exp(edge+swing*float64(1-2*(i%2)))
		e.Points = append(e.Points, Point{Date: d.AddDate(0, 0, i).Format(time.DateOnly), Value: v, Benchmark: b})
	}
	return e
}

func TestVerdicts(t *testing.T) {
	flat := run("x", 20, 0.004, 0.005)
	flat.Flattered = "too good"
	none := run("x", 20, 0, 0.01)
	for i := range none.Points {
		none.Points[i].Benchmark = 0
	}
	for name, c := range map[string]struct {
		e    Entry
		want string
	}{
		"luck": {run("x", 20, 0.001, 0.01), Unclear}, "ahead": {run("x", 20, 0.004, 0.005), Ahead},
		"behind": {run("x", 20, -0.004, 0.005), Behind}, "early": {run("x", MinReturns-1, 0.004, 0.005), Early},
		"same": {run("x", 20, 0, 0.00001), Same}, "flattered": {flat, Flattered}, "no prices": {none, Unknown},
	} {
		r, ok := Score(c.e)
		if !ok || r.Verdict != c.want {
			t.Errorf("%s: %+v", name, r)
		}
		judged := c.want != Early && c.want != Same && c.want != Unknown
		if (r.Luck != nil) != judged || (r.LuckHigh != nil) != judged {
			t.Errorf("%s: luck shown or missing: %+v", name, r)
		}
		// The band and the chance must tell the same story.
		if judged && (*r.Lead > *r.LuckHigh || *r.Lead < *r.LuckLow) != (*r.Luck < Unlikely) {
			t.Errorf("%s: lead %v, band %v to %v, luck %v", name, *r.Lead, *r.LuckLow, *r.LuckHigh, *r.Luck)
		}
	}
	if _, ok := Score(Entry{Capital: 1000}); ok {
		t.Error("scored without a value")
	}
}

func TestDataCostAndYears(t *testing.T) {
	e := run("x", 400, 0, 0.001)
	last := len(e.Points) - 1
	for i := range e.Points {
		e.Points[i].DataCost = 100 * float64(i+1) / 400
	}
	e.Points[last].Value, e.Points[last].Benchmark = 1200, 1100
	r, _ := Score(e)
	y := yearsBetween(e.From, e.Points[last].Date)
	if !r.PerYear || !near(r.Return, math.Pow(1.1, 1/y)-1, 1e-9) || !near(*r.BeforeData, math.Pow(1.2, 1/y)-1, 1e-9) || !near(*r.Lead, 0, 1e-9) {
		t.Fatalf("%+v", r)
	}
	// A data cost above the capital leaves less than nothing.
	for i := range e.Points {
		e.Points[i].DataCost *= 15
		e.Points[i].Value = e.Points[i].Benchmark * math.Exp(-0.001*float64(i+1)+0.002*float64(i%2))
	}
	if r, _ = Score(e); r.Verdict != Behind || !r.LuckBeforeData || r.Luck == nil || r.Return > -0.5 {
		t.Fatalf("%+v", r)
	}
}

func TestHeadline(t *testing.T) {
	sec := func(es ...Entry) string { return NewSection(es, 0).Headline }
	luck, spy := run("Lucky", 20, 0.001, 0.01), run("S&P 500", 20, 0, 0)
	for want, got := range map[string]string{
		"No results yet.":         sec(),
		"Too early to say.":       sec(run("A", 3, 0, 0.01), spy),
		"Nothing to compare":      sec(spy),
		"It is ahead":             sec(luck, spy),
		"1 of 2 is ahead":         sec(luck, run("B", 20, -0.001, 0.01)),
		"None of the 2":           sec(run("A", 20, -0.001, 0.01), run("B", 20, -0.001, 0.01)),
		"Bad did worse than":      sec(luck, run("Bad", 20, -0.004, 0.005)),
		"Good is ahead of the S&": sec(run("Good", 20, 0.01, 0.005), luck),
	} {
		if !strings.Contains(got, want) {
			t.Errorf("%q does not contain %q", got, want)
		}
	}
	// One of many that looks good is probably luck.
	many := []Entry{run("Best", 20, 0.0021, 0.005)}
	for range 9 {
		many = append(many, run("Other", 20, -0.001, 0.01))
	}
	if h := sec(many...); !strings.Contains(h, "with 10 strategies compared") {
		t.Error(h)
	}
}

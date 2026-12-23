// Package scoreboard puts every strategy next to the same money held in the
// S&P 500 (SPY) and says how much of the difference luck alone could explain
// (D-077). It is pure: callers load the values, this package only does
// arithmetic. It reads results and changes nothing.
//
// The luck test looks at how much a strategy gained on SPY each day (each week
// for long tests), as log returns, whose sum is exactly the final lead. When a
// strategy has no edge that average is zero, and Student's t distribution says
// how far from zero it still ends up by chance.
package scoreboard

import (
	"fmt"
	"math"
	"strings"
	"time"
)

const (
	// MinReturns is the fewest daily or weekly returns that are judged. A
	// 30-day run has about 20.
	MinReturns = 15
	// Unlikely is the chance below which luck no longer explains a lead.
	Unlikely = 0.05
)

// Verdicts.
const (
	Ahead     = "ahead"     // by more than luck explains
	Behind    = "behind"    // by more than bad luck explains
	Unclear   = "unclear"   // luck explains the difference
	Flattered = "flattered" // ahead, in a test that is known to look too good
	Same      = "same"      // it holds the benchmark itself
	Early     = "early"     // too few days
	Unknown   = "unknown"   // no benchmark prices
)

// Point is the value of the strategy and of the benchmark after one day. Both
// start from Entry.Capital.
type Point struct {
	Date             string
	Value, Benchmark float64
	// DataCost is the market-data cost so far, not yet taken off Value.
	DataCost float64
}

// Entry is one strategy to score.
type Entry struct {
	ID     string
	Name   string
	Kind   string // trading | daily | portfolio | longterm
	Status string // running | paused | finished | stopped | test
	From   string // first day
	Ends   string // planned last day, if any
	// Capital is what both started with; Points are oldest first.
	Capital float64
	Points  []Point
	// Flattered says why a good result of this test means little, if so.
	Flattered string
}

// Row is one scored strategy. Returns are fractions, a year each when PerYear
// is set and in total otherwise. Lead, LuckLow and LuckHigh are differences
// from Benchmark.
type Row struct {
	ID      string  `json:"id"`
	Name    string  `json:"name"`
	Kind    string  `json:"kind"`
	Status  string  `json:"status"`
	From    string  `json:"from"`
	To      string  `json:"to"`
	Ends    string  `json:"ends,omitempty"`
	Returns int     `json:"returns"` // daily or weekly returns compared
	PerYear bool    `json:"per_year"`
	Return  float64 `json:"return"` // after every cost
	// BeforeData is the return without the market-data cost, when there is one.
	BeforeData *float64 `json:"before_data,omitempty"`
	Benchmark  *float64 `json:"benchmark,omitempty"`
	Lead       *float64 `json:"lead,omitempty"`
	// LuckLow and LuckHigh hold the lead of a strategy without an edge 9 times
	// out of 10.
	LuckLow  *float64 `json:"luck_low,omitempty"`
	LuckHigh *float64 `json:"luck_high,omitempty"`
	// Luck is the chance that a strategy without an edge does at least this
	// well (when ahead) or this badly (when behind).
	Luck *float64 `json:"luck,omitempty"`
	// LuckBeforeData: the market-data cost used up all the money, so luck was
	// judged without it.
	LuckBeforeData bool   `json:"luck_before_data,omitempty"`
	Verdict        string `json:"verdict"`
	Note           string `json:"note,omitempty"`
}

// Section is a group of rows that may be compared with each other.
type Section struct {
	Headline string `json:"headline"`
	Rows     []Row  `json:"rows"`
	// LeftOut counts runs that ended after a few days.
	LeftOut int `json:"left_out,omitempty"`
}

// Board is GET /api/v1/scoreboard. Runs went forward day by day, Tests replay
// past prices.
type Board struct {
	GeneratedAt time.Time `json:"generated_at"`
	Benchmark   string    `json:"benchmark"`
	MinReturns  int       `json:"min_returns"`
	Runs        Section   `json:"runs"`
	Tests       Section   `json:"tests"`
}

// Score compares one strategy with the benchmark. It returns false when the
// strategy has no value yet.
func Score(e Entry) (Row, bool) {
	if len(e.Points) == 0 || e.Capital <= 0 {
		return Row{}, false
	}
	last := e.Points[len(e.Points)-1]
	r := Row{ID: e.ID, Name: e.Name, Kind: e.Kind, Status: e.Status, From: e.From, To: last.Date, Ends: e.Ends,
		Returns: len(e.Points), Verdict: Unknown, Note: e.Flattered}
	years := 1.0
	if y := yearsBetween(e.From, last.Date); y >= 0.995 { // a full year of trading days may be a day or two short
		years, r.PerYear = y, true
	}
	rate := func(growth float64) float64 {
		if growth <= 0 { // more than everything is gone
			return growth - 1
		}
		return math.Pow(growth, 1/years) - 1
	}
	r.Return = rate((last.Value - last.DataCost) / e.Capital)
	if last.DataCost > 0 {
		r.BeforeData = ptr(rate(last.Value / e.Capital))
	}
	if last.Benchmark <= 0 {
		return r, true
	}
	bench := last.Benchmark / e.Capital
	r.Benchmark = ptr(rate(bench))
	r.Lead = ptr(r.Return - *r.Benchmark)

	gains, ok := gainsOn(e, true)
	ruined := !ok
	if ruined {
		if gains, ok = gainsOn(e, false); !ok {
			r.Verdict = Behind
			return r, true
		}
	}
	n := float64(len(gains))
	mean, sd := meanSD(gains)
	switch {
	case len(gains) < MinReturns:
		r.Verdict = Early
		return r, true
	case sd < 3e-4 && math.Abs(*r.Lead) < 0.01:
		r.Verdict = Same
		return r, true
	case sd == 0:
		return r, true // nothing to measure luck with
	}
	t := mean / (sd / math.Sqrt(n))
	if ruined {
		r.Verdict = Behind
		if t >= 0 { // the trades did fine; the data cost is no matter of luck
			return r, true
		}
		r.LuckBeforeData = true
	}
	reach := tQuantile(1-Unlikely, n-1) * sd * math.Sqrt(n)
	r.LuckLow = ptr(rate(bench*math.Exp(-reach)) - *r.Benchmark)
	r.LuckHigh = ptr(rate(bench*math.Exp(reach)) - *r.Benchmark)
	r.Luck = ptr(tTail(math.Abs(t), n-1))
	switch {
	case ruined:
	case *r.Luck > Unlikely:
		r.Verdict = Unclear
	case t < 0:
		r.Verdict = Behind
	case e.Flattered != "":
		r.Verdict = Flattered
	default:
		r.Verdict = Ahead
	}
	return r, true
}

// gainsOn are the log returns over those of the benchmark. False when the
// money ran out.
func gainsOn(e Entry, withData bool) ([]float64, bool) {
	prev := 0.0
	out := make([]float64, 0, len(e.Points))
	for _, p := range e.Points {
		v := p.Value
		if withData {
			v -= p.DataCost
		}
		if v <= 0 || p.Benchmark <= 0 {
			return nil, false
		}
		now := math.Log(v / p.Benchmark)
		out, prev = append(out, now-prev), now
	}
	return out, true
}

// NewSection scores a group and sums it up in words.
func NewSection(entries []Entry, leftOut int) Section {
	s := Section{Rows: []Row{}, LeftOut: leftOut}
	for _, e := range entries {
		if r, ok := Score(e); ok {
			s.Rows = append(s.Rows, r)
		}
	}
	s.Headline = headline(s.Rows)
	return s
}

func headline(rows []Row) string {
	if len(rows) == 0 {
		return "No results yet."
	}
	var best *Row
	judged, early, ahead, flattered := 0, 0, 0, 0
	var worse []string
	for i := range rows {
		r := &rows[i]
		switch r.Verdict {
		case Early:
			early++
			continue
		case Same, Unknown:
			continue
		}
		judged++
		switch {
		case r.Verdict == Behind:
			worse = append(worse, r.Name)
		case r.Verdict == Flattered || r.Note != "" && *r.Lead > 0:
			flattered++
		case *r.Lead > 0:
			ahead++
			if best == nil || *r.Luck < *best.Luck {
				best = r
			}
		}
	}
	if judged == 0 {
		if early > 0 {
			return fmt.Sprintf("Too early to say. Luck can be judged after %d trading days.", MinReturns)
		}
		return "Nothing to compare with the S&P 500 yet."
	}
	var out string
	switch {
	case best != nil && best.Verdict == Ahead:
		// The best of several looks good by chance more often than one alone.
		if any := 1 - math.Pow(1-*best.Luck, float64(judged)); any <= Unlikely {
			out = best.Name + " is ahead of the S&P 500 by more than luck usually explains."
		} else {
			out = fmt.Sprintf("%s is ahead of the S&P 500 by more than luck usually explains. But with %d strategies compared, there is a %.0f%% chance that at least one does this well by luck alone.", best.Name, judged, any*100)
		}
	case ahead > 0 && judged == 1:
		out = "It is ahead of the S&P 500, but not by more than luck explains."
	case ahead > 0:
		verb := "are"
		if ahead == 1 {
			verb = "is"
		}
		out = fmt.Sprintf("%d of %d %s ahead of the S&P 500, but not by more than luck explains.", ahead, judged, verb)
	case flattered > 0:
		out = "Only a test that is known to look too good is ahead of the S&P 500."
	case judged == 1:
		out = "It has not beaten the S&P 500."
	default:
		out = fmt.Sprintf("None of the %d has beaten the S&P 500.", judged)
	}
	if len(worse) > 0 {
		out += " " + join(worse) + " did worse than bad luck explains."
	}
	return out
}

func join(names []string) string {
	n := len(names)
	switch {
	case n == 1:
		return names[0]
	case n > 3:
		return fmt.Sprintf("%d of them", n)
	}
	return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
}

func ptr(x float64) *float64 { return &x }

func yearsBetween(a, b string) float64 {
	x, err1 := time.Parse(time.DateOnly, a)
	y, err2 := time.Parse(time.DateOnly, b)
	if err1 != nil || err2 != nil {
		return 0
	}
	return y.Sub(x).Hours() / 24 / 365.25
}

func meanSD(v []float64) (mean, sd float64) {
	if len(v) < 2 {
		return 0, 0
	}
	for _, x := range v {
		mean += x
	}
	mean /= float64(len(v))
	for _, x := range v {
		sd += (x - mean) * (x - mean)
	}
	return mean, math.Sqrt(sd / float64(len(v)-1))
}

// tTail is the chance that Student's t with df degrees of freedom is at least
// t (t ≥ 0).
func tTail(t, df float64) float64 { return 0.5 * incBeta(df/2, 0.5, df/(df+t*t)) }

// tQuantile is the t that is not exceeded with chance p (p > 0.5).
func tQuantile(p, df float64) float64 {
	lo, hi := 0.0, 1000.0
	for range 60 {
		if mid := (lo + hi) / 2; tTail(mid, df) > 1-p {
			lo = mid
		} else {
			hi = mid
		}
	}
	return hi
}

// incBeta is the regularised incomplete beta function, by Lentz's continued
// fraction.
func incBeta(a, b, x float64) float64 {
	if x <= 0 {
		return 0
	}
	if x >= 1 {
		return 1
	}
	if x > (a+1)/(a+b+2) {
		return 1 - incBeta(b, a, 1-x)
	}
	la, _ := math.Lgamma(a)
	lb, _ := math.Lgamma(b)
	lab, _ := math.Lgamma(a + b)
	front := math.Exp(lab-la-lb+a*math.Log(x)+b*math.Log(1-x)) / a
	nz := func(v float64) float64 {
		if math.Abs(v) < 1e-300 {
			return 1e-300
		}
		return v
	}
	c, d := 1.0, 1/nz(1-(a+b)*x/(a+1))
	f := d
	for m := 1.0; m < 500; m++ {
		k := m * (b - m) * x / ((a + 2*m - 1) * (a + 2*m))
		d, c = 1/nz(1+k*d), nz(1+k/c)
		f *= d * c
		k = -(a + m) * (a + b + m) * x / ((a + 2*m) * (a + 2*m + 1))
		d, c = 1/nz(1+k*d), nz(1+k/c)
		f *= d * c
		if math.Abs(d*c-1) < 1e-14 {
			break
		}
	}
	return front * f
}

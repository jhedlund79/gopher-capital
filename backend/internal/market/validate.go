package market

import (
	"fmt"
	"math"
	"time"
)

// Issue severities.
const (
	SeverityError   = "error"   // the datum must not be used for trading decisions
	SeverityWarning = "warning" // usable, but reported
)

// Issue is one data-quality problem.
type Issue struct {
	Severity string    `json:"severity"`
	Code     string    `json:"code"`
	Symbol   string    `json:"symbol"`
	Time     time.Time `json:"time,omitzero"`
	Message  string    `json:"message"`
}

// ValidateBar checks a single bar for internal consistency.
func ValidateBar(b Bar) []Issue {
	var out []Issue
	add := func(code, msg string) {
		out = append(out, Issue{Severity: SeverityError, Code: code, Symbol: b.Symbol, Time: b.Start, Message: msg})
	}
	if _, err := b.Timeframe.Duration(); err != nil {
		add("bad_timeframe", err.Error())
		return out
	}
	for name, v := range map[string]float64{"open": b.Open, "high": b.High, "low": b.Low, "close": b.Close} {
		if !(v > 0) || math.IsInf(v, 0) {
			add("bad_price", fmt.Sprintf("%s price %v is not a positive number", name, v))
		}
	}
	if len(out) > 0 {
		return out
	}
	if b.High < math.Max(b.Open, b.Close) || b.Low > math.Min(b.Open, b.Close) || b.Low > b.High {
		add("ohlc_inconsistent", fmt.Sprintf("OHLC inconsistent: o=%v h=%v l=%v c=%v", b.Open, b.High, b.Low, b.Close))
	}
	if b.Volume < 0 || b.TradeCount < 0 {
		add("bad_volume", "negative volume or trade count")
	}
	if b.Start.Second() != 0 || b.Start.Nanosecond() != 0 {
		add("misaligned", "bar start is not on a minute boundary")
	}
	return out
}

// IsComplete reports whether the bar has fully closed at now. Bars still
// forming must never be used as if they were final.
func IsComplete(b Bar, now time.Time) bool { return !now.Before(b.End()) }

// EveningHour is when a day's closing prices are in, New York time: an hour
// after the close, well past the 15-minute delay of free history.
const EveningHour = 17

// DayClosed reports whether the trading day of a daily bar is over at now.
func DayClosed(b Bar, now time.Time) bool {
	t := now.In(Exchange)
	d := ExchangeDate(b.Start)
	return d < ExchangeDate(now) || d == ExchangeDate(now) && t.Hour() >= EveningHour
}

// SeriesReport describes the quality of one symbol's bars for one session.
type SeriesReport struct {
	Symbol       string      `json:"symbol"`
	Timeframe    Timeframe   `json:"timeframe"`
	SessionDate  string      `json:"session_date"`
	Expected     int         `json:"expected_bars"` // complete bars the session should have by now
	Present      int         `json:"present_bars"`
	Missing      []time.Time `json:"missing,omitempty"`
	Incomplete   int         `json:"incomplete_bars"` // bars still forming (excluded)
	LatestBarEnd time.Time   `json:"latest_bar_end,omitzero"`
	Stale        bool        `json:"stale"`
	Issues       []Issue     `json:"issues,omitempty"`
	Usable       bool        `json:"usable"`   // no errors and not stale
	Coverage     float64     `json:"coverage"` // Present / Expected
}

// ValidationConfig tunes series validation.
type ValidationConfig struct {
	// StaleAfter: during an open session, the series is stale if the newest
	// complete bar ended more than this long ago. Default: 3 bar lengths.
	StaleAfter time.Duration
	// MinCoverage: below this share of expected bars a warning is raised.
	// IEX bars are often missing for quiet minutes because IEX only sees a
	// small share of volume. Default 0.8.
	MinCoverage float64
}

// ValidateSeries checks bars (one symbol, one timeframe) against a session at
// time now. Bars outside the session are reported and ignored.
func ValidateSeries(symbol string, tf Timeframe, s Session, bars []Bar, now time.Time, cfg ValidationConfig) (SeriesReport, error) {
	d, err := tf.Duration()
	if err != nil {
		return SeriesReport{}, err
	}
	if cfg.StaleAfter == 0 {
		cfg.StaleAfter = 3 * d
	}
	if cfg.MinCoverage == 0 {
		cfg.MinCoverage = 0.8
	}
	r := SeriesReport{Symbol: symbol, Timeframe: tf, SessionDate: s.Date}

	expected, err := ExpectedBarStarts(s, tf)
	if err != nil {
		return r, err
	}
	present := make(map[int64]bool, len(bars))
	for _, b := range bars {
		if b.Start.Before(s.Open) || !b.Start.Before(s.Close) {
			r.Issues = append(r.Issues, Issue{Severity: SeverityWarning, Code: "outside_session", Symbol: symbol, Time: b.Start, Message: "bar outside regular session ignored"})
			continue
		}
		if !IsComplete(b, now) {
			r.Incomplete++
			continue
		}
		if present[b.Start.Unix()] {
			r.Issues = append(r.Issues, Issue{Severity: SeverityError, Code: "duplicate", Symbol: symbol, Time: b.Start, Message: "duplicate bar"})
			continue
		}
		r.Issues = append(r.Issues, ValidateBar(b)...)
		present[b.Start.Unix()] = true
		r.Present++
		if b.End().After(r.LatestBarEnd) {
			r.LatestBarEnd = b.End()
		}
	}
	for _, t := range expected {
		if now.Before(t.Add(d)) {
			break // not due yet
		}
		r.Expected++
		if !present[t.Unix()] {
			r.Missing = append(r.Missing, t)
		}
	}
	if r.Expected > 0 {
		r.Coverage = float64(r.Present) / float64(r.Expected)
		if r.Coverage < cfg.MinCoverage {
			r.Issues = append(r.Issues, Issue{Severity: SeverityWarning, Code: "low_coverage", Symbol: symbol,
				Message: fmt.Sprintf("only %d of %d expected bars present (%.0f%%)", r.Present, r.Expected, 100*r.Coverage)})
		}
	}

	// Staleness only matters while the session is live.
	if !now.Before(s.Open) && now.Before(s.Close) && r.Expected > 0 {
		ref := r.LatestBarEnd
		if ref.IsZero() {
			ref = s.Open
		}
		if now.Sub(ref) > cfg.StaleAfter {
			r.Stale = true
			r.Issues = append(r.Issues, Issue{Severity: SeverityError, Code: "stale", Symbol: symbol,
				Message: fmt.Sprintf("newest complete bar ended %s ago (limit %s)", now.Sub(ref).Round(time.Second), cfg.StaleAfter)})
		}
	}
	r.Usable = !r.Stale && !hasErrors(r.Issues) && r.Present > 0
	return r, nil
}

// ValidateQuote checks a quote's sanity and freshness at now.
func ValidateQuote(q Quote, now time.Time, maxAge time.Duration) []Issue {
	var out []Issue
	add := func(sev, code, msg string) {
		out = append(out, Issue{Severity: sev, Code: code, Symbol: q.Symbol, Time: q.Time, Message: msg})
	}
	if !(q.BidPrice > 0) || !(q.AskPrice > 0) {
		add(SeverityError, "no_quote", "bid or ask missing")
		return out
	}
	if q.BidPrice > q.AskPrice {
		add(SeverityError, "crossed", fmt.Sprintf("crossed quote: bid %v > ask %v", q.BidPrice, q.AskPrice))
	}
	if maxAge > 0 && now.Sub(q.Time) > maxAge {
		add(SeverityError, "stale", fmt.Sprintf("quote is %s old (limit %s)", now.Sub(q.Time).Round(time.Second), maxAge))
	}
	if q.Time.After(now.Add(5 * time.Second)) {
		add(SeverityError, "future", "quote timestamp is in the future")
	}
	return out
}

func hasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Severity == SeverityError {
			return true
		}
	}
	return false
}

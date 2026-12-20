// Package indicators computes technical indicators over bar series. All
// functions are pure and return a slice aligned with the input, holding NaN
// where the indicator is not yet defined (warm-up).
package indicators

import (
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// NaN is the warm-up placeholder.
var NaN = math.NaN()

func nans(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = NaN
	}
	return out
}

// Closes extracts closing prices.
func Closes(bars []market.Bar) []float64 {
	out := make([]float64, len(bars))
	for i, b := range bars {
		out[i] = b.Close
	}
	return out
}

// EMA is the exponential moving average, seeded with the simple average of
// the first period values (defined from index period-1).
func EMA(values []float64, period int) []float64 {
	out := nans(len(values))
	if period <= 0 || len(values) < period {
		return out
	}
	sum := 0.0
	for i := range period {
		sum += values[i]
	}
	prev := sum / float64(period)
	out[period-1] = prev
	k := 2 / float64(period+1)
	for i := period; i < len(values); i++ {
		prev = values[i]*k + prev*(1-k)
		out[i] = prev
	}
	return out
}

// RSI is Wilder's relative strength index (defined from index period).
func RSI(closes []float64, period int) []float64 {
	out := nans(len(closes))
	if period <= 0 || len(closes) <= period {
		return out
	}
	var gain, loss float64
	for i := 1; i <= period; i++ {
		d := closes[i] - closes[i-1]
		if d > 0 {
			gain += d
		} else {
			loss -= d
		}
	}
	avgG, avgL := gain/float64(period), loss/float64(period)
	out[period] = rsiValue(avgG, avgL)
	n := float64(period)
	for i := period + 1; i < len(closes); i++ {
		d := closes[i] - closes[i-1]
		g, l := math.Max(d, 0), math.Max(-d, 0)
		avgG = (avgG*(n-1) + g) / n
		avgL = (avgL*(n-1) + l) / n
		out[i] = rsiValue(avgG, avgL)
	}
	return out
}

func rsiValue(avgGain, avgLoss float64) float64 {
	switch {
	case avgLoss == 0 && avgGain == 0:
		return 50
	case avgLoss == 0:
		return 100
	}
	return 100 - 100/(1+avgGain/avgLoss)
}

// TrueRange returns each bar's true range (the first bar uses high-low).
func TrueRange(bars []market.Bar) []float64 {
	out := make([]float64, len(bars))
	for i, b := range bars {
		tr := b.High - b.Low
		if i > 0 {
			pc := bars[i-1].Close
			tr = math.Max(tr, math.Max(math.Abs(b.High-pc), math.Abs(b.Low-pc)))
		}
		out[i] = tr
	}
	return out
}

// ATR is Wilder's average true range (defined from index period-1).
func ATR(bars []market.Bar, period int) []float64 {
	tr := TrueRange(bars)
	out := nans(len(bars))
	if period <= 0 || len(tr) < period {
		return out
	}
	sum := 0.0
	for i := range period {
		sum += tr[i]
	}
	prev := sum / float64(period)
	out[period-1] = prev
	n := float64(period)
	for i := period; i < len(tr); i++ {
		prev = (prev*(n-1) + tr[i]) / n
		out[i] = prev
	}
	return out
}

// VWAP is the session-anchored volume-weighted average price, reset at the
// start of each exchange-local trading day. It uses each bar's own VWAP when
// present (more accurate than the typical price), else (H+L+C)/3.
func VWAP(bars []market.Bar) []float64 {
	out := nans(len(bars))
	var pv, vol float64
	day := ""
	for i, b := range bars {
		if d := market.ExchangeDate(b.Start); d != day {
			day, pv, vol = d, 0, 0
		}
		p := b.VWAP
		if !(p > 0) {
			p = (b.High + b.Low + b.Close) / 3
		}
		pv += p * float64(b.Volume)
		vol += float64(b.Volume)
		if vol > 0 {
			out[i] = pv / vol
		}
	}
	return out
}

// ROC is the rate of change over period bars: close/close[i-period] - 1.
func ROC(closes []float64, period int) []float64 {
	out := nans(len(closes))
	for i := period; i < len(closes) && period > 0; i++ {
		if closes[i-period] != 0 {
			out[i] = closes[i]/closes[i-period] - 1
		}
	}
	return out
}

// RelativeVolume compares each bar's volume with the average volume of bars
// at the same exchange-local time of day over up to lookbackSessions previous
// sessions in the input. Comparing like-for-like times removes the intraday
// volume "smile" (busy open/close, quiet midday). NaN when no history.
func RelativeVolume(bars []market.Bar, lookbackSessions int) []float64 {
	out := nans(len(bars))
	history := map[string][]float64{} // "15:04" -> volumes from earlier sessions, oldest first
	pending := map[string]float64{}   // current session's volumes, folded into history at day change
	day := ""
	flush := func() {
		for k, v := range pending {
			h := append(history[k], v)
			if len(h) > lookbackSessions {
				h = h[len(h)-lookbackSessions:]
			}
			history[k] = h
		}
		pending = map[string]float64{}
	}
	for i, b := range bars {
		local := b.Start.In(market.Exchange)
		if d := local.Format(time.DateOnly); d != day {
			flush()
			day = d
		}
		key := local.Format("15:04")
		if h := history[key]; len(h) > 0 {
			sum := 0.0
			for _, v := range h {
				sum += v
			}
			if avg := sum / float64(len(h)); avg > 0 {
				out[i] = float64(b.Volume) / avg
			}
		}
		pending[key] = float64(b.Volume)
	}
	return out
}

// Last returns the final value of s, or NaN if empty.
func Last(s []float64) float64 {
	if len(s) == 0 {
		return NaN
	}
	return s[len(s)-1]
}

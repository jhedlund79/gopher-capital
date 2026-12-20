package rules

import (
	"fmt"
	"math"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/indicators"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// featureKey identifies one computed series.
type featureKey struct {
	name   string
	period int
}

func (k featureKey) label() string {
	if k.period > 0 {
		return fmt.Sprintf("%s_%d", k.name, k.period)
	}
	return k.name
}

// frame holds the bars of one evaluation and the series computed over them.
// Every series is aligned with bars; NaN means "not defined here".
type frame struct {
	bars       []market.Bar
	sess       market.Session
	orMinutes  int
	todayStart int // index of today's first regular-session bar (len(bars) if none)
	series     map[featureKey][]float64
	prevClose  float64
	prevHigh   float64
	prevLow    float64
	dur        time.Duration // bar length (Bar.End parses the timeframe; computed once)
}

func newFrame(bars []market.Bar, sess market.Session, orMinutes int) *frame {
	f := &frame{bars: bars, sess: sess, orMinutes: orMinutes, todayStart: len(bars), series: map[featureKey][]float64{},
		prevClose: math.NaN(), prevHigh: math.NaN(), prevLow: math.NaN()}
	if len(bars) > 0 {
		f.dur = bars[len(bars)-1].End().Sub(bars[len(bars)-1].Start)
	}
	for i, b := range bars {
		if f.inSession(b) {
			f.todayStart = i
			break
		}
	}
	// Prior regular session: the last exchange date before today's open.
	prevDay := ""
	for i := f.todayStart - 1; i >= 0; i-- {
		b := bars[i]
		if !b.Start.Before(sess.Open) || !regularHours(b.Start) {
			continue
		}
		d := market.ExchangeDate(b.Start)
		if prevDay == "" {
			prevDay = d
			f.prevClose, f.prevHigh, f.prevLow = b.Close, b.High, b.Low
			continue
		}
		if d != prevDay {
			break
		}
		f.prevHigh, f.prevLow = math.Max(f.prevHigh, b.High), math.Min(f.prevLow, b.Low)
	}
	return f
}

func (f *frame) inSession(b market.Bar) bool {
	return !b.Start.Before(f.sess.Open) && b.Start.Before(f.sess.Close)
}

func regularHours(t time.Time) bool {
	l := t.In(market.Exchange)
	m := l.Hour()*60 + l.Minute()
	return m >= 9*60+30 && m < 16*60
}

// minutesSinceOpen is measured to the end of bar i.
func (f *frame) minutesSinceOpen(i int) float64 {
	return f.end(i).Sub(f.sess.Open).Minutes()
}

// end is the end time of bar i.
func (f *frame) end(i int) time.Time { return f.bars[i].Start.Add(f.dur) }

// get returns (computing once) the series for a feature.
func (f *frame) get(k featureKey) []float64 {
	if s, ok := f.series[k]; ok {
		return s
	}
	s := f.compute(k)
	f.series[k] = s
	return s
}

func nanSeries(n int) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = math.NaN()
	}
	return out
}

func (f *frame) compute(k featureKey) []float64 {
	bars, n := f.bars, len(f.bars)
	per := func(fn func(b market.Bar) float64) []float64 {
		out := make([]float64, n)
		for i, b := range bars {
			out[i] = fn(b)
		}
		return out
	}
	today := func(fn func(i int) float64) []float64 {
		out := nanSeries(n)
		for i := f.todayStart; i < n; i++ {
			if f.inSession(bars[i]) {
				out[i] = fn(i)
			}
		}
		return out
	}
	switch k.name {
	case FClose:
		return indicators.Closes(bars)
	case FOpen:
		return per(func(b market.Bar) float64 { return b.Open })
	case FHigh:
		return per(func(b market.Bar) float64 { return b.High })
	case FLow:
		return per(func(b market.Bar) float64 { return b.Low })
	case FVolume:
		return per(func(b market.Bar) float64 { return float64(b.Volume) })
	case FRangePct:
		return per(func(b market.Bar) float64 {
			if b.Close <= 0 {
				return math.NaN()
			}
			return (b.High - b.Low) / b.Close * 100
		})
	case FEMA:
		return indicators.EMA(indicators.Closes(bars), k.period)
	case FSMA:
		return sma(indicators.Closes(bars), k.period)
	case FRSI:
		return indicators.RSI(indicators.Closes(bars), k.period)
	case FATR:
		return indicators.ATR(bars, k.period)
	case FVWAP:
		return indicators.VWAP(bars)
	case FDistVWAPct:
		vw := f.get(featureKey{name: FVWAP})
		return per2(n, func(i int) float64 {
			if !(vw[i] > 0) {
				return math.NaN()
			}
			return (bars[i].Close/vw[i] - 1) * 100
		})
	case FRVol:
		return indicators.RelativeVolume(bars, k.period)
	case FROC:
		r := indicators.ROC(indicators.Closes(bars), k.period)
		for i := range r {
			r[i] *= 100
		}
		return r
	case FMinutes:
		return today(f.minutesSinceOpen)
	case FPrevClose:
		return today(func(int) float64 { return f.prevClose })
	case FPrevHigh:
		return today(func(int) float64 { return f.prevHigh })
	case FPrevLow:
		return today(func(int) float64 { return f.prevLow })
	case FGapPct:
		return today(func(int) float64 {
			if !(f.prevClose > 0) {
				return math.NaN()
			}
			return (bars[f.todayStart].Open/f.prevClose - 1) * 100
		})
	case FDayHigh, FDayLow:
		out := nanSeries(n)
		hi, lo := math.Inf(-1), math.Inf(1)
		for i := f.todayStart; i < n; i++ {
			if !f.inSession(bars[i]) {
				continue
			}
			if i > f.todayStart {
				if k.name == FDayHigh {
					out[i] = hi
				} else {
					out[i] = lo
				}
			}
			hi, lo = math.Max(hi, bars[i].High), math.Min(lo, bars[i].Low)
		}
		return out
	case FORHigh, FORLow:
		return f.openingRange(k.name == FORHigh)
	}
	return nanSeries(n)
}

func per2(n int, fn func(i int) float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = fn(i)
	}
	return out
}

// openingRange is the high (or low) of today's bars that start within the
// first orMinutes, defined only on bars that start after the range ended.
func (f *frame) openingRange(high bool) []float64 {
	n := len(f.bars)
	out := nanSeries(n)
	end := f.sess.Open.Add(time.Duration(f.orMinutes) * time.Minute)
	v := math.NaN()
	seen := false
	for i := f.todayStart; i < n; i++ {
		b := f.bars[i]
		if !f.inSession(b) {
			continue
		}
		if b.Start.Before(end) {
			switch {
			case !seen:
				v, seen = b.High, true
				if !high {
					v = b.Low
				}
			case high:
				v = math.Max(v, b.High)
			default:
				v = math.Min(v, b.Low)
			}
			continue
		}
		if seen {
			out[i] = v
		}
	}
	return out
}

// sma is the simple moving average (defined from index period-1).
func sma(values []float64, period int) []float64 {
	out := nanSeries(len(values))
	if period <= 0 || len(values) < period {
		return out
	}
	sum := 0.0
	for i, v := range values {
		sum += v
		if i >= period {
			sum -= values[i-period]
		}
		if i >= period-1 {
			out[i] = sum / float64(period)
		}
	}
	return out
}

// warmupFor is the bars a feature needs before its first defined value.
func warmupFor(o Operand) int {
	switch o.Feature {
	case FEMA, FSMA, FATR:
		return o.Period
	case FRSI, FROC:
		return o.Period + 1
	}
	return 1
}

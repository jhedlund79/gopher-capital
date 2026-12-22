// Package calibration compares real Alpaca paper fills with the quote
// seen when each order was sent, to check the simulator's slippage
// assumption (SIM_SLIPPAGE_BPS) against the market.
//
// Slippage is measured in basis points against the touch: a buy against
// the ask, a sell against the bid. Positive means the fill was worse
// than the touch (the simulator's model), negative means it was better.
package calibration

import (
	"math"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
)

// MinSamples is how many measured fills a recommendation needs.
const MinSamples = 30

// MaxRecommendedBps caps a recommendation; anything above it points at
// bad data (a stale quote) rather than real slippage.
const MaxRecommendedBps = 100

// Status says how the configured slippage compares with the fills.
type Status string

const (
	// StatusInsufficient: fewer than MinSamples measured fills.
	StatusInsufficient Status = "insufficient_data"
	// StatusOK: the configured slippage is at least the recommendation.
	StatusOK Status = "ok"
	// StatusOptimistic: real fills are worse than the simulator assumes,
	// so backtests and the simulation overstate results.
	StatusOptimistic Status = "optimistic"
)

// SideStats summarizes one side's fills.
type SideStats struct {
	N         int     `json:"n"`
	MeanBps   float64 `json:"mean_bps"`
	MedianBps float64 `json:"median_bps"`
	P75Bps    float64 `json:"p75_bps"`
	P90Bps    float64 `json:"p90_bps"`
	WorstBps  float64 `json:"worst_bps"`
	// SpreadBps is the median quoted spread at submit.
	SpreadBps float64 `json:"spread_bps"`
}

// Report is the calibration result.
type Report struct {
	GeneratedAt   time.Time `json:"generated_at"`
	Since         time.Time `json:"since"`
	ConfiguredBps float64   `json:"configured_bps"`
	Buy           SideStats `json:"buy"`
	Sell          SideStats `json:"sell"`
	All           SideStats `json:"all"`
	// RecommendedBps is the 75th percentile of adverse slippage, rounded
	// up to a whole bp; 0 until MinSamples fills are measured.
	RecommendedBps float64 `json:"recommended_bps"`
	Status         Status  `json:"status"`
	MinSamples     int     `json:"min_samples"`
	Message        string  `json:"message"`
}

// SlippageBps is a fill's slippage against the touch it was sent at, and
// false when the fill has no usable quote.
func SlippageBps(f broker.Fill) (float64, bool) {
	if f.Bid <= 0 || f.Ask <= 0 || f.Ask < f.Bid || f.Price <= 0 {
		return 0, false
	}
	px := float64(f.Price) / 100
	if f.Side == broker.Sell {
		return (f.Bid - px) / f.Bid * 1e4, true
	}
	return (px - f.Ask) / f.Ask * 1e4, true
}

// Compute builds the report from paper fills and the configured
// slippage assumption.
func Compute(fills []broker.Fill, configuredBps float64, since, now time.Time) Report {
	var buy, sell, all, bSpread, sSpread, aSpread []float64
	for _, f := range fills {
		bps, ok := SlippageBps(f)
		if !ok {
			continue
		}
		spread := (f.Ask - f.Bid) / ((f.Ask + f.Bid) / 2) * 1e4
		if f.Side == broker.Sell {
			sell, sSpread = append(sell, bps), append(sSpread, spread)
		} else {
			buy, bSpread = append(buy, bps), append(bSpread, spread)
		}
		all, aSpread = append(all, bps), append(aSpread, spread)
	}
	r := Report{
		GeneratedAt: now.UTC(), Since: since.UTC(), ConfiguredBps: configuredBps, MinSamples: MinSamples,
		Buy: stats(buy, bSpread), Sell: stats(sell, sSpread), All: stats(all, aSpread),
	}
	if len(all) < MinSamples {
		r.Status = StatusInsufficient
		r.Message = "Not enough measured paper fills yet to judge the slippage setting."
		return r
	}
	rec := math.Ceil(max(r.All.P75Bps, 0))
	r.RecommendedBps = min(rec, MaxRecommendedBps)
	if configuredBps >= r.RecommendedBps {
		r.Status = StatusOK
		r.Message = "The configured slippage is at least as pessimistic as real paper fills."
	} else {
		r.Status = StatusOptimistic
		r.Message = "Real paper fills are worse than the simulator assumes: backtest and simulation results are too rosy."
	}
	return r
}

// Effective is the slippage to use when auto-calibration is on: the
// recommendation when it is higher than the configured value, never
// lower (calibration only ever makes the model more pessimistic).
func Effective(configuredBps float64, r Report) float64 {
	if r.Status == StatusOptimistic && r.RecommendedBps > configuredBps {
		return r.RecommendedBps
	}
	return configuredBps
}

func stats(v, spread []float64) SideStats {
	if len(v) == 0 {
		return SideStats{}
	}
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	var sum float64
	for _, x := range s {
		sum += x
	}
	return SideStats{
		N: len(s), MeanBps: round2(sum / float64(len(s))), MedianBps: round2(pct(s, 50)),
		P75Bps: round2(pct(s, 75)), P90Bps: round2(pct(s, 90)), WorstBps: round2(s[len(s)-1]),
		SpreadBps: round2(median(spread)),
	}
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	return pct(s, 50)
}

// pct is the p-th percentile of sorted s with linear interpolation.
func pct(s []float64, p float64) float64 {
	if len(s) == 0 {
		return 0
	}
	pos := p / 100 * float64(len(s)-1)
	lo := int(math.Floor(pos))
	hi := int(math.Ceil(pos))
	return s[lo] + (s[hi]-s[lo])*(pos-float64(lo))
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

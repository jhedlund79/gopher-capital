// Package leaderboard scores local AI models against what actually
// happened. Every entry signal can carry verdicts from the configured
// (primary) model and from optional shadow models. Each verdict is turned
// into "would approve" (a valid BUY at or above the gate threshold) and
// compared with the signal's outcome: the realized trade when the
// simulation took it, otherwise a replay of the signal's stop and target
// over the stored bars of that session (the would-be trade).
//
// Scoring is read-only and has no effect on any decision.
package leaderboard

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// Verdict is one model's review of one entry signal.
type Verdict struct {
	Model      string
	Shadow     bool
	SignalUID  string
	Symbol     string
	Valid      bool
	Error      string
	Action     string
	Confidence float64
	LatencyMs  int64
	CreatedAt  time.Time
}

// Approves reports whether the verdict would let an entry through the gate.
func (v Verdict) Approves(minConfidence float64) bool {
	return v.Valid && v.Action == "BUY" && v.Confidence >= minConfidence
}

// SignalInfo is what replay needs from an entry signal.
type SignalInfo struct {
	UID       string
	Symbol    string
	Timeframe market.Timeframe
	BarStart  time.Time
	Price     float64
	Stop      float64
	Target    float64
	// Taken is true when the simulation entered on this signal: its
	// outcome is the realized trade (pending until the trade closes).
	Taken bool
}

// Outcome is how an entry signal turned out.
type Outcome struct {
	Known     bool    `json:"known"`
	Win       bool    `json:"win"`
	ReturnPct float64 `json:"return_pct"`
	// Source is trade (realized by the simulation), replay (would-be trade
	// replayed over stored bars) or pending (not resolved yet).
	Source string `json:"source"`
	Exit   string `json:"exit,omitempty"` // stop | target | close (replay only)
}

// Pending is the outcome of a signal that has not resolved yet.
var Pending = Outcome{Source: "pending"}

// TradeOutcome converts a realized trade.
func TradeOutcome(netPnLCents int64, costBasisCents int64) Outcome {
	o := Outcome{Known: true, Win: netPnLCents > 0, Source: "trade"}
	if costBasisCents > 0 {
		o.ReturnPct = round(float64(netPnLCents)/float64(costBasisCents)*100, 3)
	}
	return o
}

// Replay plays a would-be long entry at the signal price forward over
// bars: the stop is checked before the target in every bar (conservative),
// and an intraday position still open at the end of the signal's exchange
// day is closed at the last bar's close, like the simulation's end-of-day
// exit. Daily signals resolve on the next bar. Costs are ignored. The
// outcome is pending while the day is still running.
func Replay(sig SignalInfo, bars []market.Bar, now time.Time) Outcome {
	if sig.Price <= 0 {
		return Pending
	}
	entry := sig.Price
	exit := func(price float64, how string) Outcome {
		r := (price - entry) / entry * 100
		return Outcome{Known: true, Win: r > 0, ReturnPct: round(r, 3), Source: "replay", Exit: how}
	}
	sorted := slices.Clone(bars)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Start.Before(sorted[j].Start) })
	day := market.ExchangeDate(sig.BarStart)
	intraday := sig.Timeframe == "" || sig.Timeframe.Intraday()
	var last *market.Bar
	for i := range sorted {
		b := &sorted[i]
		if !b.Start.After(sig.BarStart) {
			continue
		}
		if intraday && market.ExchangeDate(b.Start) != day {
			break
		}
		if sig.Stop > 0 && b.Low <= sig.Stop {
			return exit(math.Min(sig.Stop, b.Open), "stop")
		}
		if sig.Target > 0 && b.High >= sig.Target {
			return exit(sig.Target, "target")
		}
		last = b
		if !intraday {
			return exit(b.Close, "close")
		}
	}
	if last == nil || market.ExchangeDate(now) <= day {
		return Pending
	}
	return exit(last.Close, "close")
}

// ModelScore is one leaderboard row.
type ModelScore struct {
	Rank   int    `json:"rank"`
	Model  string `json:"model"`
	Role   string `json:"role"`   // primary | shadow | primary+shadow
	Active bool   `json:"active"` // currently configured (primary or shadow)

	Verdicts    int     `json:"verdicts"`
	Invalid     int     `json:"invalid"`
	InvalidRate float64 `json:"invalid_rate"`
	Approvals   int     `json:"approvals"`
	Buys        int     `json:"buys"`
	Holds       int     `json:"holds"`
	Sells       int     `json:"sells"`
	NoActions   int     `json:"no_actions"`

	AvgLatencyMs float64 `json:"avg_latency_ms"`
	P95LatencyMs int64   `json:"p95_latency_ms"`

	// Agreement with the gate: share of signals where this model's
	// approve/veto matched the primary model's (shadow verdicts only).
	AgreementN   int      `json:"agreement_n"`
	AgreementPct *float64 `json:"agreement_pct"`

	// Outcome scoring over verdicts whose signal resolved.
	Resolved      int      `json:"resolved"`
	Correct       int      `json:"correct"`
	AccuracyPct   *float64 `json:"accuracy_pct"`
	ApprovedWins  int      `json:"approved_wins"`
	ApprovedLoss  int      `json:"approved_losses"`
	VetoedWins    int      `json:"vetoed_wins"`   // missed winners
	VetoedLosses  int      `json:"vetoed_losses"` // losers avoided
	PrecisionPct  *float64 `json:"precision_pct"` // win rate of approvals
	AvgReturnPct  *float64 `json:"avg_approved_return_pct"`
	LiftPct       *float64 `json:"lift_pct"` // accuracy minus the strategy-only baseline on the same signals
	LastVerdictAt string   `json:"last_verdict_at,omitempty"`
}

// Cell is one model's verdict in the recent-signals grid.
type Cell struct {
	Action     string  `json:"action,omitempty"`
	Confidence float64 `json:"confidence"`
	Valid      bool    `json:"valid"`
	Approves   bool    `json:"approves"`
	LatencyMs  int64   `json:"latency_ms"`
	Shadow     bool    `json:"shadow"`
	Error      string  `json:"error,omitempty"`
}

// SignalRow is one recent signal with every model's verdict.
type SignalRow struct {
	UID      string          `json:"uid"`
	Symbol   string          `json:"symbol"`
	At       string          `json:"at"`
	Outcome  Outcome         `json:"outcome"`
	Verdicts map[string]Cell `json:"verdicts"`
}

// Baseline is the strategy without AI: approve every signal.
type Baseline struct {
	Resolved   int      `json:"resolved"`
	Wins       int      `json:"wins"`
	WinRatePct *float64 `json:"win_rate_pct"`
	AvgReturn  *float64 `json:"avg_return_pct"`
}

// Board is the full leaderboard.
type Board struct {
	GeneratedAt   string       `json:"generated_at"`
	Since         string       `json:"since"`
	MinConfidence float64      `json:"min_confidence"`
	PrimaryModel  string       `json:"primary_model"`
	ShadowModels  []string     `json:"shadow_models"`
	Signals       int          `json:"signals"`
	Resolved      int          `json:"resolved"`
	Baseline      Baseline     `json:"baseline"`
	Models        []ModelScore `json:"models"`
	Recent        []SignalRow  `json:"recent"`
}

// Input is everything Score needs.
type Input struct {
	Now           time.Time
	Since         time.Time
	MinConfidence float64
	PrimaryModel  string
	ShadowModels  []string
	Verdicts      []Verdict
	Outcomes      map[string]Outcome // by signal UID
	RecentLimit   int
}

type acc struct {
	s        ModelScore
	primary  bool
	shadow   bool
	lat      []int64
	conf     float64
	retSum   float64
	retN     int
	baseWins int
	last     time.Time
}

// Score builds the leaderboard.
func Score(in Input) Board {
	if in.RecentLimit <= 0 {
		in.RecentLimit = 25
	}
	b := Board{GeneratedAt: in.Now.UTC().Format(time.RFC3339), Since: in.Since.UTC().Format(time.RFC3339),
		MinConfidence: in.MinConfidence, PrimaryModel: in.PrimaryModel, ShadowModels: slices.Clone(in.ShadowModels)}
	if b.ShadowModels == nil {
		b.ShadowModels = []string{}
	}

	// The gate's decision per signal: the latest primary verdict.
	gate := map[string]Verdict{}
	signals := map[string]*SignalRow{}
	for _, v := range in.Verdicts {
		if !v.Shadow {
			if g, ok := gate[v.SignalUID]; !ok || v.CreatedAt.After(g.CreatedAt) {
				gate[v.SignalUID] = v
			}
		}
		row := signals[v.SignalUID]
		if row == nil {
			row = &SignalRow{UID: v.SignalUID, Symbol: v.Symbol, At: v.CreatedAt.UTC().Format(time.RFC3339), Verdicts: map[string]Cell{}}
			if o, ok := in.Outcomes[v.SignalUID]; ok {
				row.Outcome = o
			} else {
				row.Outcome = Pending
			}
			signals[v.SignalUID] = row
		}
		if t, _ := time.Parse(time.RFC3339, row.At); v.CreatedAt.Before(t) {
			row.At = v.CreatedAt.UTC().Format(time.RFC3339)
		}
		row.Verdicts[v.Model] = Cell{Action: v.Action, Confidence: v.Confidence, Valid: v.Valid,
			Approves: v.Approves(in.MinConfidence), LatencyMs: v.LatencyMs, Shadow: v.Shadow, Error: v.Error}
	}

	models := map[string]*acc{}
	for _, v := range in.Verdicts {
		a := models[v.Model]
		if a == nil {
			a = &acc{s: ModelScore{Model: v.Model}}
			models[v.Model] = a
		}
		if v.Shadow {
			a.shadow = true
		} else {
			a.primary = true
		}
		s := &a.s
		s.Verdicts++
		if v.CreatedAt.After(a.last) {
			a.last = v.CreatedAt
		}
		if v.LatencyMs > 0 {
			a.lat = append(a.lat, v.LatencyMs)
		}
		if !v.Valid {
			s.Invalid++
		} else {
			switch v.Action {
			case "BUY":
				s.Buys++
			case "SELL":
				s.Sells++
			case "HOLD":
				s.Holds++
			default:
				s.NoActions++
			}
		}
		approve := v.Approves(in.MinConfidence)
		if approve {
			s.Approvals++
		}
		if g, ok := gate[v.SignalUID]; ok && v.Shadow && g.Model != v.Model {
			s.AgreementN++
			if approve == g.Approves(in.MinConfidence) {
				a.conf++
			}
		}
		o, ok := in.Outcomes[v.SignalUID]
		if !ok || !o.Known {
			continue
		}
		s.Resolved++
		if o.Win {
			a.baseWins++
		}
		switch {
		case approve && o.Win:
			s.ApprovedWins++
		case approve:
			s.ApprovedLoss++
		case o.Win:
			s.VetoedWins++
		default:
			s.VetoedLosses++
		}
		if approve == o.Win {
			s.Correct++
		}
		if approve {
			a.retSum += o.ReturnPct
			a.retN++
		}
	}

	for _, sig := range signals {
		if sig.Outcome.Known {
			b.Resolved++
			b.Baseline.Resolved++
			if sig.Outcome.Win {
				b.Baseline.Wins++
			}
		}
	}
	b.Signals = len(signals)
	if b.Baseline.Resolved > 0 {
		b.Baseline.WinRatePct = pct(b.Baseline.Wins, b.Baseline.Resolved)
		sum := 0.0
		for _, sig := range signals {
			if sig.Outcome.Known {
				sum += sig.Outcome.ReturnPct
			}
		}
		b.Baseline.AvgReturn = ptr(round(sum/float64(b.Baseline.Resolved), 3))
	}

	active := map[string]bool{}
	if in.PrimaryModel != "" {
		active[in.PrimaryModel] = true
	}
	for _, m := range in.ShadowModels {
		active[m] = true
	}
	for _, a := range models {
		s := &a.s
		switch {
		case a.primary && a.shadow:
			s.Role = "primary+shadow"
		case a.shadow:
			s.Role = "shadow"
		default:
			s.Role = "primary"
		}
		s.Active = active[s.Model]
		s.InvalidRate = round(float64(s.Invalid)/float64(s.Verdicts), 4)
		if len(a.lat) > 0 {
			var sum int64
			for _, l := range a.lat {
				sum += l
			}
			s.AvgLatencyMs = round(float64(sum)/float64(len(a.lat)), 1)
			slices.Sort(a.lat)
			s.P95LatencyMs = a.lat[int(math.Ceil(0.95*float64(len(a.lat))))-1]
		}
		if s.AgreementN > 0 {
			s.AgreementPct = ptr(round(a.conf/float64(s.AgreementN)*100, 1))
		}
		if s.Resolved > 0 {
			s.AccuracyPct = pct(s.Correct, s.Resolved)
			s.LiftPct = ptr(round(*s.AccuracyPct-*pct(a.baseWins, s.Resolved), 1))
		}
		if n := s.ApprovedWins + s.ApprovedLoss; n > 0 {
			s.PrecisionPct = pct(s.ApprovedWins, n)
		}
		if a.retN > 0 {
			s.AvgReturnPct = ptr(round(a.retSum/float64(a.retN), 3))
		}
		if !a.last.IsZero() {
			s.LastVerdictAt = a.last.UTC().Format(time.RFC3339)
		}
		b.Models = append(b.Models, *s)
	}
	// Models configured but without verdicts yet still get a row.
	for m := range active {
		if _, ok := models[m]; !ok {
			role := "shadow"
			if m == in.PrimaryModel {
				role = "primary"
			}
			b.Models = append(b.Models, ModelScore{Model: m, Role: role, Active: true})
		}
	}
	slices.SortFunc(b.Models, compareScores)
	for i := range b.Models {
		b.Models[i].Rank = i + 1
	}
	if b.Models == nil {
		b.Models = []ModelScore{}
	}

	rows := make([]SignalRow, 0, len(signals))
	for _, r := range signals {
		rows = append(rows, *r)
	}
	slices.SortFunc(rows, func(x, y SignalRow) int { return cmp.Or(cmp.Compare(y.At, x.At), cmp.Compare(x.UID, y.UID)) })
	if len(rows) > in.RecentLimit {
		rows = rows[:in.RecentLimit]
	}
	b.Recent = rows
	return b
}

// compareScores ranks by accuracy, then evidence, reliability and speed.
// Models without resolved signals rank last.
func compareScores(x, y ModelScore) int {
	if (x.AccuracyPct == nil) != (y.AccuracyPct == nil) {
		if x.AccuracyPct == nil {
			return 1
		}
		return -1
	}
	if x.AccuracyPct != nil {
		if c := cmp.Compare(*y.AccuracyPct, *x.AccuracyPct); c != 0 {
			return c
		}
	}
	return cmp.Or(
		cmp.Compare(y.Resolved, x.Resolved),
		cmp.Compare(x.InvalidRate, y.InvalidRate),
		cmp.Compare(y.Verdicts, x.Verdicts),
		cmp.Compare(x.AvgLatencyMs, y.AvgLatencyMs),
		cmp.Compare(x.Model, y.Model),
	)
}

func pct(n, d int) *float64 { return ptr(round(float64(n)/float64(d)*100, 1)) }

func ptr(f float64) *float64 { return &f }

func round(f float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(f*p) / p
}

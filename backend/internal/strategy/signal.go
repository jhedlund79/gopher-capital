package strategy

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Signal is a persisted strategy decision (ENTER_LONG or EXIT_LONG).
type Signal struct {
	ID              int64              `json:"id"`
	UID             string             `json:"uid"`
	StrategyID      string             `json:"strategy_id"`
	StrategyVersion int                `json:"strategy_version"`
	ParamsHash      string             `json:"params_hash"`
	Symbol          string             `json:"symbol"`
	Timeframe       market.Timeframe   `json:"timeframe"`
	BarStart        time.Time          `json:"bar_start"`
	GeneratedAt     time.Time          `json:"generated_at"`
	Action          Action             `json:"action"`
	Score           float64            `json:"score"`
	Price           float64            `json:"price"`
	Stop            float64            `json:"stop,omitempty"`
	Target          float64            `json:"target,omitempty"`
	Indicators      map[string]float64 `json:"indicators"`
	Reasons         []Check            `json:"reasons"`
	Feed            market.Feed        `json:"feed"`
	Status          string             `json:"status"`
	StatusReason    string             `json:"status_reason,omitempty"`
}

// NewSignal builds a Signal from an actionable evaluation. The UID is
// deterministic, so re-scanning the same bar never creates a duplicate.
func NewSignal(s Strategy, ev Evaluation, tf market.Timeframe, feed market.Feed, now time.Time) (Signal, error) {
	if ev.Action != ActionEnterLong && ev.Action != ActionExitLong {
		return Signal{}, fmt.Errorf("evaluation action %q is not a signal", ev.Action)
	}
	reasons := ev.Entry
	if ev.Action == ActionExitLong {
		reasons = ev.Exit
	}
	return Signal{
		UID: fmt.Sprintf("%s|v%d|%s|%s|%s|%s|%s", s.ID(), s.Version(), s.ParamsHash(), ev.Symbol, tf,
			ev.BarStart.UTC().Format(time.RFC3339), ev.Action),
		StrategyID: s.ID(), StrategyVersion: s.Version(), ParamsHash: s.ParamsHash(),
		Symbol: ev.Symbol, Timeframe: tf, BarStart: ev.BarStart.UTC(), GeneratedAt: now.UTC(),
		Action: ev.Action, Score: ev.Score, Price: ev.Price, Stop: ev.Stop, Target: ev.Target,
		Indicators: ev.Indicators, Reasons: reasons, Feed: feed, Status: "new",
	}, nil
}

// MarshalReasons is a helper for storage.
func (s Signal) MarshalReasons() string { b, _ := json.Marshal(s.Reasons); return string(b) }

// MarshalIndicators is a helper for storage.
func (s Signal) MarshalIndicators() string { b, _ := json.Marshal(s.Indicators); return string(b) }

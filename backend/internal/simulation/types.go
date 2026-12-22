package simulation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/sim"
	"github.com/jhedlund79/gopher-capital/backend/internal/money"
)

// SessionStatus is the lifecycle of a simulation run.
type SessionStatus string

// Session statuses (match the simulation_sessions CHECK constraint).
const (
	StatusRunning   SessionStatus = "running"
	StatusPaused    SessionStatus = "paused"
	StatusCompleted SessionStatus = "completed"
	StatusAborted   SessionStatus = "aborted"
)

// Session is one forward-running simulation (normally 30 calendar days).
type Session struct {
	ID              string        `json:"id"`
	Name            string        `json:"name"`
	Status          SessionStatus `json:"status"`
	StartingCapital money.Cents   `json:"starting_capital_cents"`
	DurationDays    int           `json:"duration_days"`
	Feed            string        `json:"market_data_feed"`
	StartedAt       time.Time     `json:"started_at"`
	EndsAt          time.Time     `json:"ends_at"`
	EndedAt         *time.Time    `json:"ended_at,omitempty"`
	Notes           string        `json:"notes,omitempty"`
	CreatedAt       time.Time     `json:"created_at"`
	// Continuous sessions have no planned end (production mode, D-046).
	Continuous bool `json:"continuous"`
}

// ContinuousDays is the duration stored for a continuous session: about
// 100 years, so every "has the session ended?" rule keeps working
// unchanged while the session in practice never ends on its own.
const ContinuousDays = 36500

// IsContinuous reports whether a stored duration marks a continuous session.
func IsContinuous(durationDays int) bool { return durationDays >= ContinuousDays }

// Snapshot is a point-in-time portfolio valuation.
type Snapshot struct {
	AccountID      string      `json:"account_id"`
	TakenAt        time.Time   `json:"taken_at"`
	Cash           money.Cents `json:"cash_cents"`
	PositionsValue money.Cents `json:"positions_value_cents"`
	Equity         money.Cents `json:"equity_cents"`
	Realized       money.Cents `json:"realized_pnl_cents"`
	Unrealized     money.Cents `json:"unrealized_pnl_cents"`
	OpenPositions  int         `json:"open_positions"`
}

// DailyState is the per-exchange-date risk state. StartEquity leaves out the
// result of stocks bought by hand.
type DailyState struct {
	AccountID   string      `json:"account_id"`
	Date        string      `json:"date"`
	StartEquity money.Cents `json:"start_equity_cents"`
	Halted      bool        `json:"halted"`
	HaltReason  string      `json:"halt_reason,omitempty"`
	HaltedAt    *time.Time  `json:"halted_at,omitempty"`
}

// RiskEvent records a risk decision or incident.
type RiskEvent struct {
	ID         int64           `json:"id"`
	AccountID  string          `json:"account_id,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	OccurredAt time.Time       `json:"occurred_at"`
	Kind       string          `json:"kind"`
	Symbol     string          `json:"symbol,omitempty"`
	SignalUID  string          `json:"signal_uid,omitempty"`
	Blocking   bool            `json:"blocking"`
	Message    string          `json:"message"`
	Details    json.RawMessage `json:"details,omitempty"`
}

// Store persists sessions, the simulated book and risk state.
type Store interface {
	sim.Store
	CreateSession(ctx context.Context, s Session, acct broker.Account) error
	ActiveSession(ctx context.Context) (Session, bool, error)
	LatestSession(ctx context.Context) (Session, bool, error)
	SetSessionStatus(ctx context.Context, id string, st SessionStatus, endedAt time.Time, notes string, now time.Time) error
	AccountForSession(ctx context.Context, sessionID string) (broker.Account, error)
	CountEntriesSince(ctx context.Context, accountID string, since time.Time) (int, error)
	// ManualRealized is the net result of closed trades bought by hand.
	ManualRealized(ctx context.Context, accountID string) (money.Cents, error)
	EnsureDailyState(ctx context.Context, accountID, date string, startEquity money.Cents, now time.Time) (DailyState, error)
	HaltDay(ctx context.Context, accountID, date, reason string, now time.Time) error
	SaveSnapshot(ctx context.Context, s Snapshot) error
	LatestSnapshot(ctx context.Context, accountID string) (Snapshot, bool, error)
	Snapshots(ctx context.Context, accountID string, since time.Time, limit int) ([]Snapshot, error)
	RecordRiskEvent(ctx context.Context, e RiskEvent) error
	RiskEvents(ctx context.Context, sessionID string, limit int) ([]RiskEvent, error)
	Trades(ctx context.Context, accountID string, limit int) ([]broker.Trade, error)
	Fills(ctx context.Context, accountID string, limit int) ([]broker.Fill, error)
	AllFills(ctx context.Context, accountID string) ([]broker.Fill, error)
}

package safeguards

import (
	"context"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/money"
	"github.com/jhedlund79/microtrader-ai/backend/internal/risk"
)

// KeyLossLimits stores the account-level loss state.
const KeyLossLimits = "safeguards.loss_limits"

// Account-level limit defaults (on top of the engine's daily loss limit).
const (
	DefaultWeeklyLossPct   = 5.0  // % of equity at the start of the rolling 7 days
	DefaultDrawdownPct     = 10.0 // % below the highest equity since (re)arming
	DefaultOrdersPerMinute = 4    // entry orders per rolling minute
	DefaultOrdersPerDay    = 20   // all orders per exchange day (runaway breaker)
)

// sourceLossLimit is the kill switch source of a breached limit.
const sourceLossLimit = "loss_limit"

// LossState is the persisted account-level loss tracking. A breach engages
// the kill switch (and flattens); releasing the kill switch re-arms the
// limits from the equity at that moment.
type LossState struct {
	AccountID  string      `json:"account_id"`
	PeakEquity money.Cents `json:"peak_equity_cents"`
	PeakAt     *time.Time  `json:"peak_at,omitempty"`
	ArmedAt    *time.Time  `json:"armed_at,omitempty"`
	// Halted is true from a breach until the kill switch is released.
	Halted   bool       `json:"halted"`
	Reason   string     `json:"reason,omitempty"`
	HaltedAt *time.Time `json:"halted_at,omitempty"`
	// Last computed values (for the dashboard).
	Equity       money.Cents `json:"equity_cents"`
	WeekStart    money.Cents `json:"week_start_equity_cents"`
	WeeklyLoss   float64     `json:"weekly_loss_pct"`
	Drawdown     float64     `json:"drawdown_pct"`
	OrdersToday  int         `json:"orders_today"`
	OrdersMinute int         `json:"entries_last_minute"`
	CheckedAt    *time.Time  `json:"checked_at,omitempty"`
}

// EquityPoint is one equity observation.
type EquityPoint struct {
	At     time.Time
	Equity money.Cents
}

// LossDeps are the extra inputs the account-level limits need. All are
// optional; without them the limits are not checked.
type LossDeps struct {
	// Equity is the strategy's current equity in the active account (ok=false: no session).
	Equity func(ctx context.Context) (accountID string, equity money.Cents, ok bool, err error)
	// EquitySince lists equity snapshots of the account since t, oldest first.
	EquitySince func(ctx context.Context, accountID string, since time.Time) ([]EquityPoint, error)
	// OrdersSince counts orders (entries only when entriesOnly) since t.
	OrdersSince func(ctx context.Context, accountID string, since time.Time, entriesOnly bool) (int, error)
	// DayStart is the start of the current exchange day.
	DayStart func(now time.Time) time.Time
}

func normalizeLimits(c *Config) {
	if c.MaxWeeklyLossPct == 0 {
		c.MaxWeeklyLossPct = DefaultWeeklyLossPct
	}
	if c.MaxDrawdownPct == 0 {
		c.MaxDrawdownPct = DefaultDrawdownPct
	}
	if c.MaxEntriesPerMinute == 0 {
		c.MaxEntriesPerMinute = DefaultOrdersPerMinute
	}
	if c.MaxOrdersPerDay == 0 {
		c.MaxOrdersPerDay = DefaultOrdersPerDay
	}
}

func (c Config) validateLimits() error {
	switch {
	case !(c.MaxWeeklyLossPct >= 0.5 && c.MaxWeeklyLossPct <= 50):
		return fmt.Errorf("weekly loss limit must be between 0.5%% and 50%%")
	case !(c.MaxDrawdownPct >= 1 && c.MaxDrawdownPct <= 90):
		return fmt.Errorf("drawdown limit must be between 1%% and 90%%")
	case c.MaxEntriesPerMinute < 1 || c.MaxEntriesPerMinute > 60:
		return fmt.Errorf("entries per minute must be between 1 and 60")
	case c.MaxOrdersPerDay < 1 || c.MaxOrdersPerDay > 1000:
		return fmt.Errorf("orders per day must be between 1 and 1000")
	}
	return nil
}

// LossStatus reads the stored account-level loss state.
func (m *Manager) LossStatus(ctx context.Context) (LossState, error) {
	var s LossState
	_, err := m.load(ctx, KeyLossLimits, &s)
	return s, err
}

func pct(loss, base money.Cents) float64 {
	if base <= 0 || loss <= 0 {
		return 0
	}
	return float64(loss) / float64(base) * 100
}

// CheckLossLimits updates the peak, weekly loss, drawdown and order counts,
// and engages the kill switch (flattening) on a breach. It is safe to call
// often; it does nothing without LossDeps.
func (m *Manager) CheckLossLimits(ctx context.Context) (LossState, error) {
	ld := m.d.Loss
	if ld.Equity == nil || ld.EquitySince == nil {
		return LossState{}, nil
	}
	m.lossMu.Lock()
	defer m.lossMu.Unlock()
	s, err := m.LossStatus(ctx)
	if err != nil {
		return s, err
	}
	acct, eq, ok, err := ld.Equity(ctx)
	if err != nil || !ok {
		return s, err
	}
	now := m.d.Now().UTC()
	if s.AccountID != acct {
		// New account (new session): start tracking from scratch.
		s = LossState{AccountID: acct, PeakEquity: eq, PeakAt: &now}
	}
	if eq > s.PeakEquity {
		s.PeakEquity, s.PeakAt = eq, &now
	}
	from := now.Add(-7 * 24 * time.Hour)
	if s.ArmedAt != nil && s.ArmedAt.After(from) {
		from = *s.ArmedAt
	}
	week := eq
	if pts, err := ld.EquitySince(ctx, acct, from); err == nil && len(pts) > 0 {
		week = pts[0].Equity
		for _, p := range pts { // the peak also follows snapshots taken between checks
			if p.Equity > s.PeakEquity {
				s.PeakEquity = p.Equity
				at := p.At.UTC()
				s.PeakAt = &at
			}
		}
	} else if err != nil {
		return s, err
	}
	cfg := m.Config()
	s.Equity, s.WeekStart, s.CheckedAt = eq, week, &now
	s.WeeklyLoss = pct(week-eq, week)
	s.Drawdown = pct(s.PeakEquity-eq, s.PeakEquity)
	if ld.OrdersSince != nil {
		dayStart := now.Truncate(24 * time.Hour)
		if ld.DayStart != nil {
			dayStart = ld.DayStart(now)
		}
		if n, err := ld.OrdersSince(ctx, acct, dayStart, false); err == nil {
			s.OrdersToday = n
		}
		if n, err := ld.OrdersSince(ctx, acct, now.Add(-time.Minute), true); err == nil {
			s.OrdersMinute = n
		}
	}

	var breach string
	flatten := true
	switch {
	case s.WeeklyLoss >= cfg.MaxWeeklyLossPct:
		breach = fmt.Sprintf("weekly loss %.1f%% reached the %.1f%% limit (equity %s, 7-day start %s)", s.WeeklyLoss, cfg.MaxWeeklyLossPct, eq, week)
	case s.Drawdown >= cfg.MaxDrawdownPct:
		breach = fmt.Sprintf("drawdown %.1f%% from the peak %s reached the %.1f%% limit", s.Drawdown, s.PeakEquity, cfg.MaxDrawdownPct)
	case s.OrdersToday > cfg.MaxOrdersPerDay:
		breach = fmt.Sprintf("%d orders today exceeds the %d order limit (possible runaway)", s.OrdersToday, cfg.MaxOrdersPerDay)
		flatten = false // a runaway loop is stopped; open positions keep their exits
	}
	if breach != "" && !s.Halted {
		s.Halted, s.Reason, s.HaltedAt = true, breach, &now
		if err := m.save(ctx, KeyLossLimits, s); err != nil {
			return s, err
		}
		if _, err := m.Engage(ctx, "account limit: "+breach, sourceLossLimit, flatten); err != nil {
			return s, err
		}
		return s, nil
	}
	return s, m.save(ctx, KeyLossLimits, s)
}

// rearm clears a loss halt and restarts tracking from the current equity
// (called when the kill switch is released).
func (m *Manager) rearm(ctx context.Context) error {
	ld := m.d.Loss
	if ld.Equity == nil {
		return nil
	}
	m.lossMu.Lock()
	defer m.lossMu.Unlock()
	s, err := m.LossStatus(ctx)
	if err != nil {
		return err
	}
	now := m.d.Now().UTC()
	acct, eq, ok, err := ld.Equity(ctx)
	if err != nil {
		return err
	}
	if ok {
		s.AccountID, s.PeakEquity, s.PeakAt = acct, eq, &now
	}
	s.Halted, s.Reason, s.HaltedAt, s.ArmedAt = false, "", nil, &now
	return m.save(ctx, KeyLossLimits, s)
}

// lossChecks are the guard's account-level checks for an entry.
func (m *Manager) lossChecks(ctx context.Context, accountID string, now time.Time) []risk.Check {
	cfg := m.Config()
	var out []risk.Check
	add := func(name string, ok bool, format string, a ...any) {
		out = append(out, risk.Check{Name: name, Passed: ok, Blocking: true, Detail: fmt.Sprintf(format, a...)})
	}
	s, err := m.LossStatus(ctx)
	if err != nil {
		add("account_loss_limits", false, "loss limit state unreadable (fail closed): %v", err)
		return out
	}
	if s.Halted {
		add("account_loss_limits", false, "HALTED: %s", s.Reason)
	} else {
		add("account_loss_limits", true, "weekly loss %.1f%% (max %.1f%%), drawdown %.1f%% (max %.1f%%)",
			s.WeeklyLoss, cfg.MaxWeeklyLossPct, s.Drawdown, cfg.MaxDrawdownPct)
	}
	if m.d.Loss.OrdersSince != nil {
		n, err := m.d.Loss.OrdersSince(ctx, accountID, now.Add(-time.Minute), true)
		if err != nil {
			add("entry_rate", false, "order count unreadable (fail closed): %v", err)
		} else {
			add("entry_rate", n < cfg.MaxEntriesPerMinute, "%d entries in the last minute (max %d)", n, cfg.MaxEntriesPerMinute)
		}
	}
	return out
}

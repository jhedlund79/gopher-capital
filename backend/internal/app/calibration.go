package app

import (
	"context"
	"sync"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/calibration"
)

// calibrationWindow is how far back paper fills are measured.
const calibrationWindow = 90 * 24 * time.Hour

// calibrationCache keeps the last report; fills arrive slowly, so a
// report a few minutes old is as good as a fresh one.
type calibrationCache struct {
	mu  sync.Mutex
	r   calibration.Report
	at  time.Time
	set bool
}

var calCacheTTL = 10 * time.Minute

// calibrationReport measures recent Alpaca paper fills against the
// configured slippage. cached reuses a report younger than the TTL.
func (a *App) calibrationReport(ctx context.Context, cached bool) (calibration.Report, error) {
	a.calCache.mu.Lock()
	defer a.calCache.mu.Unlock()
	now := time.Now().UTC()
	if cached && a.calCache.set && now.Sub(a.calCache.at) < calCacheTTL {
		return a.calCache.r, nil
	}
	since := now.Add(-calibrationWindow)
	fills, err := a.db.Simulation().PaperFills(ctx, since, 2000)
	if err != nil {
		return calibration.Report{}, err
	}
	r := calibration.Compute(fills, a.cfg.SimSlippageBps, since, now)
	a.calCache.r, a.calCache.at, a.calCache.set = r, now, true
	return r, nil
}

// CalibrationView is GET /api/v1/calibration.
type CalibrationView struct {
	calibration.Report
	Auto         bool    `json:"auto"`
	EffectiveBps float64 `json:"effective_bps"`
}

// CalibrationStatus builds GET /api/v1/calibration.
func (a *App) CalibrationStatus(ctx context.Context) (any, error) {
	r, err := a.calibrationReport(ctx, false)
	if err != nil {
		return nil, err
	}
	return CalibrationView{Report: r, Auto: a.cfg.SimSlippageAuto, EffectiveBps: a.slippageFor(r)}, nil
}

// effectiveSlippageBps is the slippage backtests and the autopilot use:
// the configured value, raised to the measured one when
// SIM_SLIPPAGE_AUTO is on and real fills are worse.
func (a *App) effectiveSlippageBps() float64 {
	if !a.cfg.SimSlippageAuto {
		return a.cfg.SimSlippageBps
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := a.calibrationReport(ctx, true)
	if err != nil {
		a.log.Warn("fill calibration unavailable; using configured slippage", "err", err)
		return a.cfg.SimSlippageBps
	}
	return a.slippageFor(r)
}

func (a *App) slippageFor(r calibration.Report) float64 {
	if !a.cfg.SimSlippageAuto {
		return a.cfg.SimSlippageBps
	}
	return calibration.Effective(a.cfg.SimSlippageBps, r)
}

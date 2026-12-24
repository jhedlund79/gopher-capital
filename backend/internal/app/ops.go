package app

import (
	"context"
	"fmt"
	"github.com/jhedlund79/gopher-capital/backend/internal/api"
	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
	"github.com/jhedlund79/gopher-capital/backend/internal/calibration"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/heartbeat"
)

// opsState is the unattended-operation layer: the outside heartbeat
// (dead-man's switch), the phone kill switch and the periodic self-check
// (clock, disk, sleep, power settings).
type opsState struct {
	pinger *heartbeat.Pinger
	remote *heartbeat.RemoteKill
	sleep  heartbeat.SleepDetector

	mu      sync.Mutex
	checks  []heartbeat.Check
	checked time.Time
	power   heartbeat.PowerSettings
	caff    bool
	skew    *time.Duration
	// streamWait is how long the first self-check waits for the trade stream.
	streamWait time.Duration
}

// OpsView is GET /api/v1/ops (no URLs, topics or secrets).
type OpsView struct {
	Healthy    bool                       `json:"healthy"`
	Problems   []string                   `json:"problems"`
	Checks     []heartbeat.Check          `json:"checks"`
	CheckedAt  *time.Time                 `json:"checked_at,omitempty"`
	Heartbeat  heartbeat.Status           `json:"heartbeat"`
	RemoteKill heartbeat.RemoteKillStatus `json:"remote_kill"`
	LastSleep  *heartbeat.SleepGap        `json:"last_sleep,omitempty"`
	Power      heartbeat.PowerSettings    `json:"power"`
	Caffeinate bool                       `json:"caffeinate"`
	// API is request, error and latency counts since the server started.
	API *api.MetricsView `json:"api,omitempty"`
	// TradeStream is the Alpaca trade_updates connection (paper only).
	TradeStream *alpacapaper.StreamStatus `json:"trade_stream,omitempty"`
	// Splits are recent and upcoming stock splits for traded symbols.
	Splits []market.Split `json:"splits"`
}

func (a *App) buildOps() {
	o := &opsState{streamWait: 10 * time.Second}
	o.pinger = heartbeat.NewPinger(heartbeat.PingerConfig{
		URL: a.cfg.HeartbeatURL, FailURL: a.cfg.HeartbeatFailURL,
		Interval: time.Duration(a.cfg.HeartbeatInterval) * time.Second,
		Logger:   a.log.With("component", "heartbeat"),
	}, a.health)
	o.remote = heartbeat.NewRemoteKill(heartbeat.RemoteKillConfig{
		Server: a.cfg.RemoteKillServer, Topic: a.cfg.RemoteKillTopic, Secret: a.cfg.RemoteKillSecret,
		Logger: a.log.With("component", "remote_kill"),
	}, func(ctx context.Context, cmd heartbeat.KillCommand, note string) error {
		_, err := a.guards.Engage(ctx, "kill switch "+note, "phone", cmd.Flatten)
		a.audit(ctx, "remote_kill", map[string]any{"flatten": cmd.Flatten, "error": errString(err)})
		return err
	})
	a.ops = o
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// health is what the heartbeat reports: critical self-check problems plus
// the trading halts that need a person (kill switch, reconciliation).
func (a *App) health(ctx context.Context) heartbeat.Health {
	var problems []string
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := a.db.PingContext(cctx); err != nil {
		problems = append(problems, "database unreachable")
	}
	if a.guards != nil {
		if k, err := a.guards.KillSwitchState(cctx); err == nil && k.Engaged {
			problems = append(problems, "kill switch engaged")
		}
		if r, err := a.guards.ReconcileStatus(cctx); err == nil && r.Halted {
			problems = append(problems, "reconciliation halt")
		}
	}
	if a.guards != nil {
		if st, err := a.guards.LossStatus(cctx); err == nil && st.Halted {
			problems = append(problems, "account loss limit halt")
		}
	}
	a.ops.mu.Lock()
	for _, c := range a.ops.checks {
		if c.Critical && !c.OK {
			problems = append(problems, c.Name+": "+c.Detail)
		}
	}
	a.ops.mu.Unlock()
	if a.poller != nil {
		if cal, err := a.market.CachedCalendar(cctx); err == nil {
			now := time.Now()
			if _, open := cal.SessionAt(now); open {
				if r := a.poller.Last(); r != nil && now.Sub(r.FinishedAt) > 3*time.Duration(a.cfg.MarketSyncInterval)*time.Second+time.Minute {
					problems = append(problems, "market data stale")
				}
			}
		}
	}
	return heartbeat.Health{OK: len(problems) == 0, Problems: problems}
}

// selfCheck refreshes the slow checks (clock, disk, power).
func (a *App) selfCheck(ctx context.Context) {
	var checks []heartbeat.Check
	o := a.ops

	// Clock: orders, sessions and stops all depend on it.
	if a.cfg.AlpacaConfigured() {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		skew, err := heartbeat.ClockSkew(cctx, nil, a.cfg.AlpacaDataURL, time.Now)
		cancel()
		c := heartbeat.Check{Name: "clock", Critical: true, OK: true}
		switch {
		case err != nil:
			c.Detail = "could not compare with Alpaca: " + err.Error()
			c.Critical = false
			c.OK = false
		case skew > 5*time.Second || skew < -5*time.Second:
			c.OK = false
			c.Detail = fmt.Sprintf("clock is off by %s; turn on 'Set time and date automatically'", skew.Round(time.Second))
		default:
			c.Detail = fmt.Sprintf("within %s of Alpaca", absDur(skew).Round(time.Second))
		}
		if err == nil {
			o.mu.Lock()
			o.skew = &skew
			o.mu.Unlock()
		}
		checks = append(checks, c)
	}

	// Disk: SQLite, backups and logs need room.
	dir := filepath.Dir(a.cfg.DatabasePath)
	if mb, err := heartbeat.FreeDiskMB(dir); err != nil {
		checks = append(checks, heartbeat.Check{Name: "disk", Detail: err.Error()})
	} else {
		c := heartbeat.Check{Name: "disk", Critical: true, OK: mb >= int64(a.cfg.MinFreeDiskMB), Detail: fmt.Sprintf("%d MB free", mb)}
		if !c.OK {
			c.Detail += fmt.Sprintf(" (below %d MB)", a.cfg.MinFreeDiskMB)
		}
		checks = append(checks, c)
	}

	// Power: the Mac must not sleep while trading.
	ps := heartbeat.ReadPowerSettings(ctx)
	caff := heartbeat.Caffeinated(ctx, os.Getppid())
	if ps.Known || caff {
		awake := heartbeat.Check{Name: "sleep", OK: caff || ps.SystemSleepMinutes == 0}
		switch {
		case caff:
			awake.Detail = "kept awake by caffeinate (launchd agent)"
		case awake.OK:
			awake.Detail = "system sleep is off"
		default:
			awake.Detail = fmt.Sprintf("Mac sleeps after %d min; run `make mac-setup` or use the launchd agent", ps.SystemSleepMinutes)
		}
		checks = append(checks, awake)
		ar := heartbeat.Check{Name: "power_restart", OK: ps.AutoRestart, Detail: "restarts after a power failure"}
		if !ps.AutoRestart {
			ar.Detail = "will not restart after a power failure; run `make mac-setup`"
		}
		checks = append(checks, ar)
	}
	if g := o.sleep.Last(); g != nil && time.Since(g.Ended) < 24*time.Hour {
		checks = append(checks, heartbeat.Check{Name: "slept", OK: false,
			Detail: fmt.Sprintf("the Mac was asleep for %s until %s", g.Duration.Round(time.Minute), g.Ended.Local().Format("Jan 2 15:04"))})
	}

	checks = append(checks, a.backupCheck(ctx, time.Now().UTC()))
	if a.tradeStream != nil {
		st := a.tradeStream.Status()
		c := heartbeat.Check{Name: "trade_stream", OK: st.Connected,
			Detail: fmt.Sprintf("Alpaca trade updates: %d events, %d reconnects", st.Events, st.Reconnects)}
		if !st.Connected {
			c.Detail = "not connected (fills are still found by the once-a-minute check)"
			if st.Error != "" {
				c.Detail += ": " + st.Error
			}
		}
		checks = append(checks, c)
	}
	if c, ok := a.apiCheck(); ok {
		checks = append(checks, c)
	}
	if c, ok := a.ollamaCheck(ctx); ok {
		checks = append(checks, c)
	}

	// Fill calibration: real paper fills worse than the simulator assumes.
	if r, err := a.calibrationReport(ctx, true); err == nil && r.Status != calibration.StatusInsufficient {
		c := heartbeat.Check{Name: "fill_calibration", OK: r.Status == calibration.StatusOK,
			Detail: fmt.Sprintf("paper fills p75 %.1f bps vs SIM_SLIPPAGE_BPS %.1f (%d fills)", r.All.P75Bps, r.ConfiguredBps, r.All.N)}
		if !c.OK && a.cfg.SimSlippageAuto {
			c.Detail += "; backtests use the measured value"
		}
		checks = append(checks, c)
	}

	o.mu.Lock()
	prev := o.checks
	o.checks, o.checked, o.power, o.caff = checks, time.Now().UTC(), ps, caff
	o.mu.Unlock()

	// Alert when a check turns bad (not every time it stays bad).
	was := map[string]bool{}
	for _, c := range prev {
		was[c.Name] = c.OK
	}
	for _, c := range checks {
		if ok, seen := was[c.Name]; !c.OK && (!seen || ok) && c.Name != "slept" {
			a.alerts.Send(ctx, "health", "Self-check: "+c.Name, c.Detail)
		}
	}
}

func absDur(d time.Duration) time.Duration {
	if d < 0 {
		return -d
	}
	return d
}

// awaitTradeStream returns once the trade stream is connected, or after limit.
// The self-check at start-up must not report a stream that is still
// connecting; one that is still down after limit is reported as before.
func (a *App) awaitTradeStream(ctx context.Context, limit time.Duration) {
	if a.tradeStream == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for !a.tradeStream.Status().Connected {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// opsLoop runs the heartbeat, the phone kill switch, sleep detection and
// the self-check.
func (a *App) opsLoop(ctx context.Context) {
	go a.ops.pinger.Run(ctx)
	go a.ops.remote.Run(ctx)
	a.awaitTradeStream(ctx, a.ops.streamWait)
	if ctx.Err() != nil {
		return // stopped while waiting: checks would only report the shutdown
	}
	a.selfCheck(ctx)
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	lastFull := time.Now()
	lastRotate := time.Time{}
	a.ops.sleep.Observe(time.Now(), 3*time.Minute)
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if g := a.ops.sleep.Observe(time.Now(), 3*time.Minute); g != nil {
			a.log.Warn("computer was asleep", "duration", g.Duration.String())
			a.audit(ctx, "slept", map[string]any{"seconds": int(g.Duration.Seconds())})
			a.alerts.Send(ctx, "health", "The Mac was asleep",
				fmt.Sprintf("Nothing ran for %s. Open positions were not managed during that time.", g.Duration.Round(time.Minute)))
			a.selfCheck(ctx)
			lastFull = time.Now()
			continue
		}
		if time.Since(lastFull) >= 5*time.Minute {
			a.selfCheck(ctx)
			lastFull = time.Now()
		}
		a.checkHalts(ctx, time.Now())
		a.refreshSplits(ctx)
		if time.Since(lastRotate) >= time.Hour {
			lastRotate = time.Now()
			a.rotateLogs()
		}
	}
}

// OpsStatus builds GET /api/v1/ops.
func (a *App) OpsStatus(ctx context.Context) any {
	h := a.health(ctx)
	o := a.ops
	o.mu.Lock()
	v := OpsView{Healthy: h.OK, Problems: h.Problems, Checks: append([]heartbeat.Check{}, o.checks...),
		Power: o.power, Caffeinate: o.caff}
	v.Splits = a.UpcomingSplits()
	if a.tradeStream != nil {
		st := a.tradeStream.Status()
		v.TradeStream = &st
	}
	if a.metrics != nil {
		m := a.metrics.Snapshot()
		v.API = &m
	}
	if !o.checked.IsZero() {
		t := o.checked
		v.CheckedAt = &t
	}
	o.mu.Unlock()
	if v.Problems == nil {
		v.Problems = []string{}
	}
	v.Heartbeat = o.pinger.Status()
	v.RemoteKill = o.remote.Status()
	v.LastSleep = o.sleep.Last()
	return v
}

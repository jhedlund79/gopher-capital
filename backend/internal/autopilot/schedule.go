package autopilot

import (
	"context"
	"fmt"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
)

// Schedule: the nightly run starts NightlyDelay after the close on trading
// days; the weekly (deeper) run starts Saturday at WeeklyHour New York time.
const (
	NightlyDelay = 45 * time.Minute
	WeeklyHour   = 10
	monitorEvery = 15 * time.Minute
)

// sessionClose returns the close of the trading session on date, using the
// stored calendar when it covers the date, otherwise 16:00 on weekdays.
func (a *Autopilot) sessionClose(cal *market.Calendar, date time.Time) (time.Time, bool) {
	d := date.Format(time.DateOnly)
	if cal != nil && cal.Covers(d) {
		s, ok := cal.SessionOn(d)
		return s.Close, ok
	}
	if wd := date.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return time.Time{}, false
	}
	return time.Date(date.Year(), date.Month(), date.Day(), 16, 0, 0, 0, market.Exchange), true
}

func (a *Autopilot) calendar(ctx context.Context) *market.Calendar {
	if a.cfg.Calendar == nil {
		return nil
	}
	cal, err := a.cfg.Calendar(ctx)
	if err != nil {
		return nil
	}
	return cal
}

func isoWeek(t time.Time) string {
	y, w := t.ISOWeek()
	return fmt.Sprintf("%d-W%02d", y, w)
}

// due returns the scheduled run due at now ("" if none) and the state key
// and value that mark it done.
func (a *Autopilot) due(ctx context.Context, now time.Time) (trigger, key, value string) {
	s := a.Settings()
	if !s.Enabled || s.Paused {
		return "", "", ""
	}
	et := now.In(market.Exchange)
	if s.Weekly && et.Weekday() == time.Saturday && et.Hour() >= WeeklyHour {
		wk := isoWeek(et)
		if last, _, _ := a.cfg.Store.State(ctx, stateWeekly); last != wk {
			return "weekly", stateWeekly, wk
		}
	}
	if s.Nightly {
		if cl, ok := a.sessionClose(a.calendar(ctx), et); ok && !now.Before(cl.Add(NightlyDelay)) {
			d := et.Format(time.DateOnly)
			if last, _, _ := a.cfg.Store.State(ctx, stateNightly); last != d {
				return "nightly", stateNightly, d
			}
		}
	}
	return "", "", ""
}

// NextRun returns when the next scheduled run starts (nil when nothing is
// scheduled) and which kind it is.
func (a *Autopilot) NextRun(ctx context.Context) (*time.Time, string) {
	s := a.Settings()
	if !s.Enabled || s.Paused || (!s.Nightly && !s.Weekly) {
		return nil, ""
	}
	now := a.cfg.Now()
	if trig, _, _ := a.due(ctx, now); trig != "" {
		t := now.UTC()
		return &t, trig
	}
	cal := a.calendar(ctx)
	et := now.In(market.Exchange)
	lastN, _, _ := a.cfg.Store.State(ctx, stateNightly)
	lastW, _, _ := a.cfg.Store.State(ctx, stateWeekly)
	for i := 0; i < 14; i++ {
		day := time.Date(et.Year(), et.Month(), et.Day()+i, 0, 0, 0, 0, market.Exchange)
		var best *time.Time
		kind := ""
		if s.Nightly && day.Format(time.DateOnly) != lastN {
			if cl, ok := a.sessionClose(cal, day); ok {
				t := cl.Add(NightlyDelay)
				if t.After(now) {
					best, kind = &t, "nightly"
				}
			}
		}
		if s.Weekly && day.Weekday() == time.Saturday && isoWeek(day) != lastW {
			t := time.Date(day.Year(), day.Month(), day.Day(), WeeklyHour, 0, 0, 0, market.Exchange)
			if t.After(now) && (best == nil || t.Before(*best)) {
				best, kind = &t, "weekly"
			}
		}
		if best != nil {
			u := best.UTC()
			return &u, kind
		}
	}
	return nil, ""
}

// A scheduled run skipped for a passing reason (no network) is tried again
// this often, this many times.
const (
	retryEvery = 10 * time.Minute
	maxRetries = 6
)

// scheduled does one due run. It is marked first, so a crash mid-run does not
// retry in a loop; a run worth retrying is unmarked again.
func (a *Autopilot) scheduled(ctx context.Context, trig, key, val string) error {
	prev, _, err := a.cfg.Store.State(ctx, key)
	if err != nil {
		return err
	}
	if err := a.cfg.Store.PutState(ctx, key, val); err != nil {
		return err
	}
	run, err := a.RunCycle(ctx, trig)
	if err != nil {
		a.cfg.Logger.Info("autopilot scheduled run skipped", "trigger", trig, "err", err)
	}
	if !run.retry || a.retries >= maxRetries {
		a.retries, a.notBefore = 0, time.Time{}
		return nil
	}
	a.retries++
	a.notBefore = a.cfg.Now().Add(retryEvery)
	return a.cfg.Store.PutState(ctx, key, prev)
}

// Loop runs scheduled cycles and monitors promotions until ctx is done.
// Monitoring (and therefore automatic rollback) runs even when the
// autopilot is paused or switched off.
func (a *Autopilot) Loop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	var lastMonitor time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		now := a.cfg.Now()
		if trig, key, val := a.due(ctx, now); trig != "" && !now.Before(a.notBefore) {
			if err := a.scheduled(ctx, trig, key, val); err != nil {
				a.cfg.Logger.Error("autopilot schedule", "err", err)
				continue
			}
			lastMonitor = a.cfg.Now()
			continue
		}
		if now.Sub(lastMonitor) >= monitorEvery {
			lastMonitor = now
			if a.runMu.TryLock() {
				if err := a.Monitor(ctx); err != nil {
					a.cfg.Logger.Warn("autopilot monitor", "err", err)
				}
				a.runMu.Unlock()
			}
		}
	}
}

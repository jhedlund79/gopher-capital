package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/reports"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

// The monthly report (D-068) goes out through the normal alerts on the first
// morning of the next month, New York time.
const (
	monthlyHour = 10
	// monthlyWait is how many days it waits for the paper portfolios to have
	// the month's last closing prices before it goes out without them.
	monthlyWait = 4
)

// ErrNothingToReport means the month has no trading run or portfolio.
var ErrNothingToReport = errors.New("nothing to report for this month yet")

// MonthlyReport builds the report of one month. upToDate is false while a
// running paper portfolio has not been valued through lastDay, or lastDay is
// not known.
func (a *App) MonthlyReport(ctx context.Context, month, lastDay string) (m reports.Monthly, upToDate bool, err error) {
	now := time.Now()
	m = reports.Monthly{Month: month, Complete: market.ExchangeDate(now)[:7] > month, GeneratedAt: now.UTC()}
	if m.RealMoney, err = a.liveIn(ctx, month); err != nil {
		return m, false, err
	}
	if m.Trading, err = a.reports.MonthTrading(ctx, month); err != nil {
		return m, false, err
	}
	upToDate = true
	if p := a.longterm.View().Portfolio; p != nil {
		pts := make([]reports.ValuePoint, len(p.Points))
		for i, x := range p.Points {
			pts[i] = reports.ValuePoint{Date: x.Date, Value: x.Value, Benchmark: x.Benchmark}
		}
		m.Longterm = reports.HoldingsMonth("Long-term picks", p.Benchmark, pts, p.Capital, month)
		upToDate = !p.Active || lastDay != "" && p.LastDate >= lastDay
	}
	if p := a.daily.View().Paper; p != nil {
		pts := make([]reports.ValuePoint, len(p.Points))
		for i, x := range p.Points {
			pts[i] = reports.ValuePoint{Date: x.Date, Value: x.Value, Benchmark: x.Benchmark}
		}
		name := "Daily strategy"
		if r, ok := daily.RuleByID(p.Rule); ok {
			name += " (" + r.Name + ")"
		}
		m.Daily = reports.HoldingsMonth(name, "SPY", pts, p.Capital, month)
		upToDate = upToDate && (!p.Active || lastDay != "" && p.LastDate >= lastDay)
	}
	for _, h := range []*reports.MonthHoldings{m.Longterm, m.Daily} {
		if h != nil {
			h.Partial = !upToDate && h.To < lastDay
		}
	}
	if !m.Compose() {
		return m, upToDate, ErrNothingToReport
	}
	return m, upToDate, nil
}

// liveIn reports whether real money was at work in the month: the live broker
// was armed during it, which needs dry run off, or filled an order.
func (a *App) liveIn(ctx context.Context, month string) (bool, error) {
	start, err := time.ParseInLocation("2006-01", month, market.Exchange)
	if err != nil {
		return false, err
	}
	return a.db.RealMoneyBetween(ctx, start, start.AddDate(0, 1, 0))
}

// SendMonthNow sends the current month so far, for a look before month end.
func (a *App) SendMonthNow(ctx context.Context) (any, error) {
	m, _, err := a.MonthlyReport(ctx, market.ExchangeDate(time.Now())[:7], "")
	if err != nil {
		return nil, err
	}
	al := a.alerts.Send(ctx, "monthly_report", m.Title, m.Text)
	if len(al.Channels) == 0 { // shown here minutes ago: asked again for the phone
		al.Channels = []string{"dashboard"}
		if ok, err := a.alerts.Push(ctx, "monthly_report", m.Title, m.Text); err != nil {
			al.Failed = []string{"ntfy"}
		} else if ok {
			al.Channels = append(al.Channels, "ntfy")
		}
	}
	return map[string]any{"report": m, "channels": al.Channels, "failed": al.Failed}, nil
}

// MonthlyReports lists the stored reports.
func (a *App) MonthlyReports(ctx context.Context) ([]storage.MonthlyReport, error) {
	return a.db.Insights().MonthlyReports(ctx)
}

// monthlyDue returns the month to report on at now, or "". The hour keeps
// the push out of the night.
func monthlyDue(now time.Time) (month string, day int) {
	t := now.In(market.Exchange)
	if t.Hour() < monthlyHour || t.Hour() >= 22 {
		return "", 0
	}
	return time.Date(t.Year(), t.Month(), 1, 12, 0, 0, 0, market.Exchange).AddDate(0, -1, 0).Format("2006-01"), t.Day()
}

// lastSessionOf is the month's last trading day, or "" when unknown.
func lastSessionOf(cal *market.Calendar, month string) string {
	last := ""
	for _, x := range cal.Sessions() {
		if d := market.ExchangeDate(x.Open); d[:7] == month {
			last = max(last, d)
		}
	}
	return last
}

// monthlyWaiting returns when the month's report was first held back. It is
// stored, so nightly restarts do not start the wait again.
func (a *App) monthlyWaiting(ctx context.Context, month string, now time.Time) (time.Time, error) {
	const key = "monthly.waiting"
	kv, err := a.db.Insights().Settings(ctx)
	if err != nil {
		return now, err
	}
	if m, at, ok := strings.Cut(kv[key], " "); ok && m == month {
		if t, err := time.Parse(time.RFC3339, at); err == nil {
			return t, nil
		}
	}
	return now, a.db.Insights().PutSettings(ctx, map[string]string{key: month + " " + now.UTC().Format(time.RFC3339)}, now)
}

// monthlyStep sends last month's report once. It returns whether there is
// nothing left to do for that month.
func (a *App) monthlyStep(ctx context.Context, now time.Time) (bool, error) {
	month, day := monthlyDue(now)
	if month == "" {
		return false, nil
	}
	ins := a.db.Insights()
	if sent, err := ins.MonthlySent(ctx, month); err != nil || sent {
		return sent, err
	}
	lastDay := ""
	if start, err := time.ParseInLocation("2006-01", month, market.Exchange); err == nil {
		if cal, err := a.market.StoredCalendar(ctx, start, start.AddDate(0, 1, -1)); err == nil {
			lastDay = lastSessionOf(cal, month)
		}
	}
	m, upToDate, err := a.MonthlyReport(ctx, month, lastDay)
	nothing := errors.Is(err, ErrNothingToReport)
	if err != nil && !nothing {
		return false, err
	}
	if !upToDate {
		since, err := a.monthlyWaiting(ctx, month, now)
		if err != nil || day <= monthlyWait || now.Sub(since) < 24*time.Hour { // the portfolios catch up in the evening
			return false, err
		}
	}
	if nothing {
		return true, nil
	}
	if err := ins.SaveMonthly(ctx, month, m, now); err != nil {
		return false, err
	}
	if a.monthlyRetry == month { // shown on this computer before; only the phone is missing
		phone, err := a.alerts.Push(ctx, "monthly_report", m.Title, m.Text)
		if err != nil {
			return false, fmt.Errorf("monthly report to the phone, trying again: %w", err)
		}
		return true, ins.MarkMonthlySent(ctx, month, phone, now)
	}
	al := a.alerts.Send(ctx, "monthly_report", m.Title, m.Text)
	if len(al.Failed) > 0 {
		a.monthlyRetry = month
		return false, fmt.Errorf("monthly report: %v did not accept it; trying again", al.Failed)
	}
	if !slices.Contains(al.Channels, "dashboard") {
		return false, nil // suppressed as a repeat
	}
	return true, ins.MarkMonthlySent(ctx, month, slices.Contains(al.Channels, "ntfy"), now)
}

func (a *App) monthlyLoop(ctx context.Context) {
	t := time.NewTicker(15 * time.Minute)
	defer t.Stop()
	done := ""
	for {
		now := time.Now()
		if month, _ := monthlyDue(now); month != "" && month != done {
			ok, err := a.monthlyStep(ctx, now)
			if err != nil {
				a.log.Warn("monthly report", "err", err)
			}
			if ok {
				done = month
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/card"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
)

// The daily summary (D-076) goes out once per trading day, as soon as the
// paper portfolios have the day's closing prices.
const (
	// summaryLatest is the New York hour at which it stops waiting for them.
	summaryLatest = 20
	// summarySentKey stores the last day sent, so a restart sends nothing twice.
	summarySentKey = "daily_summary.sent"
)

// summaryOf collects the strategies running on date. upToDate is false while
// one that is valued in the evening does not have that day's close yet.
func (a *App) summaryOf(ctx context.Context, date string) (rs []reports.Running, spy *float64, upToDate bool, err error) {
	upToDate = true
	if id := a.engine.SessionID(ctx); id != "" {
		sess, days, err := a.reports.DailySummaries(ctx, id) // newest first
		if err != nil {
			return nil, nil, false, fmt.Errorf("trading run: %w", err)
		}
		if sess.EndedAt == nil || market.ExchangeDate(*sess.EndedAt) == date {
			r := reports.Running{Name: "Trading run", Start: sess.StartingCapital}
			if len(days) > 0 {
				d := days[0]
				r.Date, r.Value, r.Before = d.Date, d.Day.EndEquity, d.Day.StartEquity
				if d.Date == date {
					r.Notes = append(r.Notes, tradeCount(d.Day.Trades, d.Day.Wins))
					if d.Halted {
						r.Notes = append(r.Notes, "loss limit hit")
					}
				}
			}
			switch {
			case sess.EndedAt != nil:
				r.Notes = append(r.Notes, "ended")
			case sess.Status != "running":
				r.Notes = append(r.Notes, string(sess.Status))
			}
			rs = append(rs, r)
		}
	}
	add := func(pts []reports.ValuePoint, r reports.Running) {
		rs = append(rs, r)
		if x, ok := reports.BenchmarkDay(pts, date); ok && spy == nil {
			spy = &x
		}
	}
	if p := a.daily.View().Paper; p != nil && p.Active {
		pts := make([]reports.ValuePoint, len(p.Points))
		for i, x := range p.Points {
			pts[i] = reports.ValuePoint{Date: x.Date, Value: x.Value, Benchmark: x.Benchmark}
		}
		name := "Daily strategy"
		if r, ok := daily.RuleByID(p.Rule); ok {
			name = r.Name
		}
		add(pts, reports.FromPoints(name, pts, p.Capital))
		upToDate = upToDate && p.LastDate >= date
	}
	if a.invest != nil {
		for _, p := range a.invest.View().Portfolios {
			if p.Finished && p.LastDate != date {
				continue
			}
			pts := make([]reports.ValuePoint, len(p.Points))
			for i, x := range p.Points {
				pts[i] = reports.ValuePoint{Date: x.Date, Value: x.Value, Benchmark: x.Benchmark}
			}
			var notes []string
			if p.Finished {
				notes = append(notes, "finished")
			}
			add(pts, reports.FromPoints(p.Name, pts, p.Capital, notes...))
			upToDate = upToDate && p.LastDate >= date
		}
	}
	// Its prices are final only after midnight, so it shows the close before
	// and is not waited for.
	if p := a.longterm.View().Portfolio; p != nil && p.Active {
		pts := make([]reports.ValuePoint, len(p.Points))
		for i, x := range p.Points {
			pts[i] = reports.ValuePoint{Date: x.Date, Value: x.Value}
		}
		rs = append(rs, reports.FromPoints("Long-term picks", pts, p.Capital))
	}
	return rs, spy, upToDate, nil
}

func tradeCount(n, won int) string {
	switch n {
	case 0:
		return "no trades"
	case 1:
		return fmt.Sprintf("1 trade (%d won)", won)
	}
	return fmt.Sprintf("%d trades (%d won)", n, won)
}

// summaryStep sends the summary of now's trading day once. It returns whether
// there is nothing left to do for that day.
func (a *App) summaryStep(ctx context.Context, now time.Time) (bool, error) {
	t := now.In(market.Exchange)
	if t.Hour() < market.EveningHour {
		return false, nil
	}
	date := market.ExchangeDate(now)
	cal, err := a.market.StoredCalendar(ctx, now, now)
	if err != nil {
		return false, err
	}
	if _, ok := cal.SessionOn(date); !ok {
		return cal.Covers(date), nil // a day off, or not known yet
	}
	ins := a.db.Insights()
	kv, err := ins.Settings(ctx)
	if err != nil || kv[summarySentKey] == date {
		return err == nil, err
	}
	rs, spy, upToDate, err := a.summaryOf(ctx, date)
	if err != nil || !upToDate && t.Hour() < summaryLatest {
		return false, err
	}
	if len(rs) == 0 {
		return true, nil
	}
	start := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, market.Exchange)
	realMoney, err := a.db.RealMoneyBetween(ctx, start, start.AddDate(0, 0, 1))
	if err != nil {
		return false, err
	}
	sum := reports.DaySummary{Date: date, Running: rs, SPY: spy, RealMoney: realMoney}
	title, text := sum.Title(), sum.Text()
	img, err := card.PNG(sum)
	if err != nil { // the text says it all
		a.log.Warn("daily summary card", "err", err)
	}
	if a.summaryRetry == date { // shown on this computer before; only the phone is missing
		if _, err := a.alerts.PushImage(ctx, "daily_summary", title, text, img); err != nil {
			return false, fmt.Errorf("to the phone, trying again: %w", err)
		}
	} else {
		al := a.alerts.SendImage(ctx, "daily_summary", title, text, img)
		if slices.Contains(al.Failed, "ntfy") {
			a.summaryRetry = date
			return false, fmt.Errorf("the phone service did not accept it; trying again")
		}
	}
	return true, ins.PutSettings(ctx, map[string]string{summarySentKey: date}, now)
}

func (a *App) summaryLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	done := ""
	for {
		now := time.Now()
		if date := market.ExchangeDate(now); date != done {
			ok, err := a.summaryStep(ctx, now)
			if err != nil {
				a.log.Warn("daily summary", "err", err)
			}
			if ok {
				done = date
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

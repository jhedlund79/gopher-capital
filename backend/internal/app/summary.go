package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/alerts"
	"github.com/jhedlund79/gopher-capital/backend/internal/autoinvest"
	"github.com/jhedlund79/gopher-capital/backend/internal/card"
	"github.com/jhedlund79/gopher-capital/backend/internal/daily"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/reports"
	"github.com/jhedlund79/gopher-capital/backend/internal/simulation"
)

// The daily summary (D-076) goes out once per trading day, as soon as the
// paper portfolios have the day's closing prices.
const (
	// summaryLatest is the New York hour at which it stops waiting for them.
	summaryLatest = 20
	// summarySentKey stores the last day sent, so a restart sends nothing twice.
	summarySentKey = "daily_summary.sent"
	// summaryTries limits how often one summary is sent to the phone: when
	// only the answer got lost, each try is one more copy.
	summaryTries = 6
	summaryWait  = 5 * time.Minute // before the second try, then doubling
	// summaryAgain is the wait after a try that certainly did not arrive.
	// Those are not limited: an outage may last all evening.
	summaryAgain = 15 * time.Minute
)

// phoneRetry is a summary shown on this computer that the phone service has
// not confirmed.
type phoneRetry struct {
	date  string
	tries int // that may have arrived
	next  time.Time
}

// summaryOf collects the strategies running on date. upToDate is false while
// one that is valued in the evening does not have that day's close yet.
func (a *App) summaryOf(ctx context.Context, date string) (rs []reports.Running, spy *float64, upToDate bool, err error) {
	upToDate = true
	runs, err := a.db.Insights().Sessions(ctx)
	if err != nil {
		return nil, nil, false, fmt.Errorf("trading runs: %w", err)
	}
	current := a.engine.SessionID(ctx)
	for _, x := range runs { // one that ended today is in it once more
		if x.EndedAt == nil && x.ID != current || x.EndedAt != nil && market.ExchangeDate(*x.EndedAt) != date {
			continue
		}
		sess, days, err := a.reports.DailySummaries(ctx, x.ID) // newest first
		if err != nil {
			return nil, nil, false, fmt.Errorf("trading run: %w", err)
		}
		r := reports.Running{Name: "Trading run", Value: sess.StartingCapital, Before: sess.StartingCapital, Start: sess.StartingCapital}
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
		case sess.Status != simulation.StatusRunning:
			r.Notes = append(r.Notes, string(sess.Status))
		}
		rs = append(rs, r)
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
	if a.autoinvest != nil {
		if real, pts, ok := a.autoinvest.Running(); ok {
			rs = append(rs, monthlyInvesting(real, pts))
			upToDate = upToDate && pts[len(pts)-1].Date >= date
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

// monthlyInvesting describes the monthly plan. What was put in counts as its
// start, and what was bought today is not a gain of today.
func monthlyInvesting(real bool, pts []autoinvest.Point) reports.Running {
	last := pts[len(pts)-1]
	r := reports.Running{Name: "Monthly investing", Date: last.Date, Value: last.Value, Before: last.Cost, Start: last.Cost}
	if n := len(pts); n > 1 {
		r.Before = pts[n-2].Value + last.Cost - pts[n-2].Cost
	}
	if real {
		r.Notes = append(r.Notes, "real money")
	}
	return r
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
	retry := a.summaryRetry.date == date
	if retry && now.Before(a.summaryRetry.next) {
		return false, nil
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
	if !retry {
		a.summaryRetry = phoneRetry{}
	}
	var img []byte
	if a.summaryRetry.tries == 0 { // else the picture may be what the connection fails on
		var imgErr error
		if img, imgErr = card.PNG(sum); imgErr != nil { // the text says it all
			a.log.Warn("daily summary card", "err", imgErr)
		}
	}
	if retry {
		_, err = a.alerts.PushImage(ctx, "daily_summary", title, text, img)
	} else {
		if al := a.alerts.SendImage(ctx, "daily_summary", title, text, img); slices.Contains(al.Failed, "ntfy") {
			err = al.Err
		}
	}
	if err != nil {
		r := &a.summaryRetry
		r.date = date
		wait := summaryAgain
		if !alerts.NotDelivered(err) {
			r.tries++
			wait = summaryWait << (r.tries - 1)
		}
		if r.tries < summaryTries {
			r.next = now.Add(wait)
			return false, fmt.Errorf("trying again at %s: %w", r.next.UTC().Format(time.RFC3339), err)
		}
		a.log.Warn("daily summary: giving up on the phone", "tries", r.tries, "err", err)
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

package market

import (
	"sort"
	"time"
)

// Calendar answers market-hours questions from a set of known sessions.
// Dates outside [CoveredFrom, CoveredTo] are unknown, which is different from
// a holiday (a covered date with no session).
type Calendar struct {
	sessions    []Session // sorted by Open
	byDate      map[string]Session
	CoveredFrom string // YYYY-MM-DD inclusive
	CoveredTo   string // YYYY-MM-DD inclusive
}

// NewCalendar builds a Calendar. coveredFrom/coveredTo describe the date
// range the sessions were fetched for.
func NewCalendar(sessions []Session, coveredFrom, coveredTo string) *Calendar {
	s := append([]Session(nil), sessions...)
	sort.Slice(s, func(i, j int) bool { return s[i].Open.Before(s[j].Open) })
	by := make(map[string]Session, len(s))
	for _, x := range s {
		by[x.Date] = x
	}
	return &Calendar{sessions: s, byDate: by, CoveredFrom: coveredFrom, CoveredTo: coveredTo}
}

// Sessions returns the sessions in order.
func (c *Calendar) Sessions() []Session { return append([]Session(nil), c.sessions...) }

// Covers reports whether the calendar has data for the given exchange date.
func (c *Calendar) Covers(date string) bool {
	return c.CoveredFrom != "" && date >= c.CoveredFrom && date <= c.CoveredTo
}

// SessionOn returns the session for an exchange-local date (YYYY-MM-DD).
func (c *Calendar) SessionOn(date string) (Session, bool) {
	s, ok := c.byDate[date]
	return s, ok
}

// SessionAt returns the session containing t, if the market is open at t.
func (c *Calendar) SessionAt(t time.Time) (Session, bool) {
	i := sort.Search(len(c.sessions), func(i int) bool { return c.sessions[i].Close.After(t) })
	if i < len(c.sessions) && !t.Before(c.sessions[i].Open) {
		return c.sessions[i], true
	}
	return Session{}, false
}

// IsOpen reports whether the regular session is open at t.
func (c *Calendar) IsOpen(t time.Time) bool {
	_, ok := c.SessionAt(t)
	return ok
}

// Next returns the first session that has not yet closed at t (which may be
// the current session).
func (c *Calendar) Next(t time.Time) (Session, bool) {
	i := sort.Search(len(c.sessions), func(i int) bool { return c.sessions[i].Close.After(t) })
	if i < len(c.sessions) {
		return c.sessions[i], true
	}
	return Session{}, false
}

// Previous returns the last session that closed at or before t.
func (c *Calendar) Previous(t time.Time) (Session, bool) {
	i := sort.Search(len(c.sessions), func(i int) bool { return c.sessions[i].Close.After(t) })
	if i > 0 {
		return c.sessions[i-1], true
	}
	return Session{}, false
}

// Status summarizes market state at t.
type Status struct {
	Now        time.Time `json:"now"`
	IsOpen     bool      `json:"is_open"`
	Known      bool      `json:"calendar_known"` // false if t's date is outside the fetched calendar
	Session    *Session  `json:"session,omitempty"`
	NextOpen   time.Time `json:"next_open,omitzero"`
	NextClose  time.Time `json:"next_close,omitzero"`
	EarlyClose bool      `json:"early_close"`
}

// StatusAt reports market state at t. exchangeDate is t's date in the
// exchange time zone.
func (c *Calendar) StatusAt(t time.Time, exchangeDate string) Status {
	st := Status{Now: t.UTC(), Known: c.Covers(exchangeDate)}
	if s, ok := c.SessionAt(t); ok {
		st.IsOpen, st.Session, st.NextClose, st.EarlyClose = true, &s, s.Close, s.EarlyClose
		if n, ok := c.Next(s.Close); ok {
			st.NextOpen = n.Open
		}
		return st
	}
	if n, ok := c.Next(t); ok {
		st.NextOpen, st.NextClose, st.EarlyClose = n.Open, n.Close, n.EarlyClose
	}
	return st
}

// ExpectedBarStarts lists the bar open times a complete intraday series for
// the given session would contain. Bars are aligned to the session open.
func ExpectedBarStarts(s Session, tf Timeframe) ([]time.Time, error) {
	d, err := tf.Duration()
	if err != nil {
		return nil, err
	}
	if !tf.Intraday() {
		return []time.Time{s.Open}, nil
	}
	var out []time.Time
	for t := s.Open; t.Before(s.Close); t = t.Add(d) {
		out = append(out, t)
	}
	return out, nil
}

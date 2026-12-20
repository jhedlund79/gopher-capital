package market

import (
	"testing"
	"time"
)

var (
	// 2026-11-25 regular day (EST, UTC-5): 14:30–21:00 UTC.
	regular = Session{Date: "2026-11-25", Open: utc(2026, 11, 25, 14, 30), Close: utc(2026, 11, 25, 21, 0)}
	// 2026-11-26 Thanksgiving: closed. 2026-11-27 early close 13:00 ET = 18:00 UTC.
	early = Session{Date: "2026-11-27", Open: utc(2026, 11, 27, 14, 30), Close: utc(2026, 11, 27, 18, 0), EarlyClose: true}
)

func utc(y int, m time.Month, d, h, min int) time.Time {
	return time.Date(y, m, d, h, min, 0, 0, time.UTC)
}

func TestTimeframeDuration(t *testing.T) {
	for tf, want := range map[Timeframe]time.Duration{"1Min": time.Minute, "5Min": 5 * time.Minute, "1Hour": time.Hour, "1Day": 24 * time.Hour} {
		if got, err := tf.Duration(); err != nil || got != want {
			t.Errorf("%s: %v %v", tf, got, err)
		}
	}
	for _, bad := range []Timeframe{"", "5m", "0Min", "60Min", "2Day", "24Hour"} {
		if _, err := bad.Duration(); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestCalendarHolidaysAndEarlyClose(t *testing.T) {
	c := NewCalendar([]Session{early, regular}, "2026-11-25", "2026-11-28")

	if !c.IsOpen(utc(2026, 11, 25, 15, 0)) || c.IsOpen(utc(2026, 11, 25, 21, 0)) || c.IsOpen(utc(2026, 11, 25, 14, 29)) {
		t.Error("regular session open/close boundaries wrong")
	}
	if c.IsOpen(utc(2026, 11, 26, 16, 0)) {
		t.Error("open on Thanksgiving")
	}
	if !c.IsOpen(utc(2026, 11, 27, 17, 59)) || c.IsOpen(utc(2026, 11, 27, 18, 0)) {
		t.Error("early close not honoured")
	}
	if _, ok := c.SessionOn("2026-11-26"); ok || !c.Covers("2026-11-26") {
		t.Error("holiday should be covered but have no session")
	}
	if c.Covers("2026-12-01") {
		t.Error("date outside fetched range must be unknown")
	}

	st := c.StatusAt(utc(2026, 11, 26, 16, 0), "2026-11-26")
	if st.IsOpen || !st.Known || !st.NextOpen.Equal(early.Open) || !st.NextClose.Equal(early.Close) || !st.EarlyClose {
		t.Errorf("holiday status wrong: %+v", st)
	}
	st = c.StatusAt(utc(2026, 11, 25, 16, 0), "2026-11-25")
	if !st.IsOpen || st.Session.Date != "2026-11-25" || !st.NextOpen.Equal(early.Open) {
		t.Errorf("open status wrong: %+v", st)
	}
	if p, ok := c.Previous(utc(2026, 11, 26, 12, 0)); !ok || p.Date != "2026-11-25" {
		t.Errorf("previous: %+v %v", p, ok)
	}
}

func TestExpectedBarStarts(t *testing.T) {
	got, _ := ExpectedBarStarts(regular, "5Min")
	if len(got) != 78 || !got[0].Equal(regular.Open) || !got[77].Equal(utc(2026, 11, 25, 20, 55)) {
		t.Errorf("regular day: %d bars", len(got))
	}
	got, _ = ExpectedBarStarts(early, "5Min")
	if len(got) != 42 {
		t.Errorf("early close day: want 42 bars, got %d", len(got))
	}
}

func bar(start time.Time, o, h, l, c float64) Bar {
	return Bar{Symbol: "AAPL", Timeframe: "5Min", Start: start, Open: o, High: h, Low: l, Close: c, Volume: 100, TradeCount: 5, VWAP: c, Feed: FeedIEX}
}

func TestValidateBar(t *testing.T) {
	start := regular.Open
	if iss := ValidateBar(bar(start, 10, 11, 9, 10.5)); len(iss) != 0 {
		t.Errorf("good bar flagged: %v", iss)
	}
	cases := map[string]Bar{
		"ohlc_inconsistent": bar(start, 10, 9.5, 9, 10.5),
		"bad_price":         bar(start, 0, 11, 9, 10),
		"misaligned":        bar(start.Add(30*time.Second), 10, 11, 9, 10),
	}
	for code, b := range cases {
		iss := ValidateBar(b)
		if len(iss) == 0 || iss[0].Code != code {
			t.Errorf("%s: got %v", code, iss)
		}
	}
}

func TestValidateSeries(t *testing.T) {
	o := regular.Open
	full := func(n int) []Bar {
		var bs []Bar
		for i := range n {
			bs = append(bs, bar(o.Add(time.Duration(i)*5*time.Minute), 10, 11, 9, 10))
		}
		return bs
	}

	t.Run("complete and fresh", func(t *testing.T) {
		now := o.Add(30*time.Minute + 10*time.Second) // 6 bars due
		r, err := ValidateSeries("AAPL", "5Min", regular, full(6), now, ValidationConfig{})
		if err != nil || !r.Usable || r.Expected != 6 || r.Present != 6 || r.Stale || len(r.Missing) != 0 {
			t.Errorf("%+v %v", r, err)
		}
	})
	t.Run("forming bar excluded", func(t *testing.T) {
		now := o.Add(32 * time.Minute) // bar starting at +30 is still forming
		r, _ := ValidateSeries("AAPL", "5Min", regular, full(7), now, ValidationConfig{})
		if r.Incomplete != 1 || r.Present != 6 || !r.Usable {
			t.Errorf("%+v", r)
		}
	})
	t.Run("gaps reported", func(t *testing.T) {
		bs := full(6)
		bs = append(bs[:2], bs[4:]...) // drop 2 of 6
		r, _ := ValidateSeries("AAPL", "5Min", regular, bs, o.Add(30*time.Minute), ValidationConfig{})
		if len(r.Missing) != 2 || r.Coverage > 0.7 || len(r.Issues) == 0 || r.Issues[0].Code != "low_coverage" {
			t.Errorf("%+v", r)
		}
		if !r.Usable {
			t.Error("gaps alone are a warning, not an error")
		}
	})
	t.Run("stale during session", func(t *testing.T) {
		r, _ := ValidateSeries("AAPL", "5Min", regular, full(2), o.Add(60*time.Minute), ValidationConfig{})
		if !r.Stale || r.Usable {
			t.Errorf("%+v", r)
		}
	})
	t.Run("not stale after close", func(t *testing.T) {
		r, _ := ValidateSeries("AAPL", "5Min", regular, full(78), regular.Close.Add(3*time.Hour), ValidationConfig{})
		if r.Stale || !r.Usable || r.Expected != 78 || r.Coverage != 1 {
			t.Errorf("%+v", r)
		}
	})
	t.Run("duplicate and bad bar", func(t *testing.T) {
		bs := append(full(2), bar(o, 10, 11, 9, 10), bar(o.Add(10*time.Minute), 10, 9, 9, 10))
		r, _ := ValidateSeries("AAPL", "5Min", regular, bs, o.Add(15*time.Minute), ValidationConfig{})
		if r.Usable || len(r.Issues) < 2 {
			t.Errorf("%+v", r)
		}
	})
}

func TestValidateQuote(t *testing.T) {
	now := utc(2026, 11, 25, 16, 0)
	good := Quote{Symbol: "AAPL", Time: now.Add(-2 * time.Second), BidPrice: 10, AskPrice: 10.02}
	if iss := ValidateQuote(good, now, time.Minute); len(iss) != 0 {
		t.Errorf("good quote flagged: %v", iss)
	}
	crossed := good
	crossed.BidPrice = 10.05
	stale := good
	stale.Time = now.Add(-5 * time.Minute)
	empty := good
	empty.AskPrice = 0
	for name, q := range map[string]Quote{"crossed": crossed, "stale": stale, "no_quote": empty} {
		iss := ValidateQuote(q, now, time.Minute)
		if len(iss) == 0 || iss[0].Code != name {
			t.Errorf("%s: %v", name, iss)
		}
	}
}

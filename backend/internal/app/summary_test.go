package app

import (
	"bytes"
	"context"
	"image/png"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/imessage"
	"github.com/jhedlund79/gopher-capital/backend/internal/market"
	"github.com/jhedlund79/gopher-capital/backend/internal/storage"
)

func TestDailySummary(t *testing.T) {
	ctx := context.Background()
	type push struct{ title, text, body string }
	var got []push
	status := http.StatusBadGateway
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		text, _ := new(mime.WordDecoder).DecodeHeader(r.Header.Get("Message"))
		got = append(got, push{r.Header.Get("Title"), strings.ReplaceAll(text, `\n`, "\n"), string(b)})
		w.WriteHeader(status)
	}))
	defer ntfy.Close()

	at := func(d, h int) time.Time { return time.Date(2026, 12, d, h, 30, 0, 0, market.Exchange) }
	path := filepath.Join(t.TempDir(), "s.db")
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	day := func(d string, open time.Time) market.Session {
		return market.Session{Date: d, Open: open, Close: open.Add(6*time.Hour + 30*time.Minute)}
	}
	if err := db.Market().ReplaceSessions(ctx, "2026-12-01", "2026-12-27",
		[]market.Session{day("2026-12-22", at(22, 9)), day("2026-12-23", at(23, 9))}, at(1, 9)); err != nil {
		t.Fatal(err)
	}
	folio := func(name, last string, more string) []byte {
		return []byte(`{"name":"` + name + `","capital_cents":100000,"last_date":"` + last + `","points":[
			{"date":"2026-12-22","value_cents":100000,"benchmark_cents":100000}` + more + `]` + map[bool]string{true: `,"finished":true`}[name == "Old"] + `}`)
	}
	const wed = `,{"date":"2026-12-23","value_cents":101000,"benchmark_cents":100500}`
	for id, b := range map[int64][]byte{1: folio("S&P 500", "2026-12-23", wed), 2: folio("Zürich", "2026-12-22", ""), 3: folio("Old", "2026-12-22", "")} {
		if err := db.Invest().SavePortfolio(ctx, id, b, at(22, 18)); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
	env := map[string]string{"DATABASE_PATH": path, "ALERTS_NTFY_SERVER": ntfy.URL, "ALERTS_NTFY_TOPIC": "test-topic"}
	a := newTestApp(t, env)
	step := func(now time.Time, done, fails bool, pushes int) {
		t.Helper()
		if ok, err := a.summaryStep(ctx, now); ok != done || (err != nil) != fails || len(got) != pushes {
			t.Fatalf("%s: done %v err %v, %d pushes; want %v %v %d", now, ok, err, len(got), done, fails, pushes)
		}
	}
	step(at(23, 16), false, false, 0) // before the closing prices
	step(at(23, 18), false, false, 0) // one portfolio is still missing its close
	step(at(26, 18), true, false, 0)  // Saturday
	step(at(28, 18), false, false, 0) // calendar not known yet
	step(at(23, 20), false, true, 2)  // refused with the picture and without
	shown := len(a.alerts.Since(0))
	status = http.StatusOK
	step(at(23, 20).Add(time.Minute), false, false, 2) // not yet time to try again
	step(at(23, 21), true, false, 3)
	if len(a.alerts.Since(0)) != shown {
		t.Error("the retry was shown again on this computer")
	}
	if p := got[1]; p.text != "" || !strings.HasPrefix(p.body, "S&P 500: +1.0% today") {
		t.Errorf("not the text alone after a refused picture: %+v", p)
	}
	p := got[2] // a refused summary still gets its picture later
	want := "S&P 500: +1.0% today, +1.0% total, $1010.00\nZürich: +0.0% total, $1000.00, at the Dec 22 close\nSPY +0.5% today. Virtual money."
	if p.title != "Gopher Capital: Daily summary, Dec 23" || p.text != want {
		t.Errorf("push %q\n%s", p.title, p.text)
	}
	if _, err := png.Decode(bytes.NewReader([]byte(p.body))); err != nil {
		t.Errorf("picture: %v", err)
	}
	a.db.Close()
	a = newTestApp(t, env) // a restart in the evening
	step(at(23, 21), true, false, 3)
}

func TestDailySummaryTradingRun(t *testing.T) {
	ctx := context.Background()
	a := newTestApp(t, nil)
	if _, _, ok, err := a.summaryOf(ctx, market.ExchangeDate(time.Now())); err != nil || !ok {
		t.Fatalf("nothing running: %v %v", ok, err)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
		t.Fatal("start failed")
	}
	today := market.ExchangeDate(time.Now())
	rs, _, _, err := a.summaryOf(ctx, today)
	if err != nil || len(rs) != 1 || rs[0].Name != "Trading run" || rs[0].Date != today || rs[0].Notes[0] != "no trades" {
		t.Fatalf("%+v %v", rs, err)
	}
	if err := a.engine.Pause(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if rs, _, _, _ = a.summaryOf(ctx, today); rs[0].Notes[1] != "paused" {
		t.Errorf("%+v", rs)
	}
	if err := a.engine.Stop(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if rs, _, _, _ = a.summaryOf(ctx, today); len(rs) != 1 || rs[0].Notes[1] != "ended" {
		t.Errorf("ended today: %+v", rs)
	}
	if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
		t.Fatal("second start failed")
	}
	if rs, _, _, _ = a.summaryOf(ctx, today); len(rs) != 2 || len(rs[0].Notes)+len(rs[1].Notes) != 3 {
		t.Errorf("one ended and one started today: %+v", rs)
	}
	if err := a.engine.Stop(ctx, "test"); err != nil {
		t.Fatal(err)
	}
	if rs, _, _, _ = a.summaryOf(ctx, "2099-01-02"); len(rs) != 0 {
		t.Errorf("ended before: %+v", rs)
	}
}

// A phone service that never answers when there is a picture gets the text
// next, and one that never answers at all is not asked forever. One that
// refuses or cannot be reached is asked until midnight.
func TestDailySummaryPhoneWithoutAnswer(t *testing.T) {
	for _, c := range []struct {
		name            string
		hangsOnText     bool
		refuses, down   bool
		pictures, texts int
		done            bool
	}{{name: "picture", pictures: 1, texts: 1, done: true},
		{name: "everything", hangsOnText: true, pictures: 1, texts: summaryTries - 1, done: true},
		{name: "refused", refuses: true, pictures: 28, texts: 28}, // 17:05 to 23:50, every 15 minutes
		{name: "no connection", down: true}} {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			var pictures, texts atomic.Int32
			ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.Copy(io.Discard, r.Body)
				picture := r.Header.Get("Filename") != ""
				if picture {
					pictures.Add(1)
				} else {
					texts.Add(1)
				}
				if c.refuses {
					w.WriteHeader(http.StatusServiceUnavailable)
					return
				}
				if picture || c.hangsOnText {
					panic(http.ErrAbortHandler) // received, but the answer is lost
				}
			}))
			defer ntfy.Close()
			if c.down {
				ntfy.Close()
			}
			a := newTestApp(t, map[string]string{"ALERTS_NTFY_SERVER": ntfy.URL, "ALERTS_NTFY_TOPIC": "test-topic"})
			if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
				t.Fatal("start failed")
			}
			now := time.Now().In(market.Exchange)
			evening := time.Date(now.Year(), now.Month(), now.Day(), 17, 5, 0, 0, market.Exchange)
			date := market.ExchangeDate(evening)
			if err := a.db.Market().ReplaceSessions(ctx, date, date, []market.Session{{Date: date, Open: evening.Add(-7 * time.Hour), Close: evening.Add(-time.Hour)}}, now); err != nil {
				t.Fatal(err)
			}
			done := false
			for at := evening; !done && market.ExchangeDate(at) == date; at = at.Add(5 * time.Minute) {
				done, _ = a.summaryStep(ctx, at)
			}
			if done != c.done || int(pictures.Load()) != c.pictures || int(texts.Load()) != c.texts {
				t.Errorf("done %v, %d pictures, %d texts", done, pictures.Load(), texts.Load())
			}
		})
	}
}

// The Mac was offline when the summary was due: the card goes out later.
func TestDailySummaryPictureAfterOutage(t *testing.T) {
	ctx := context.Background()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	a := newTestApp(t, map[string]string{"ALERTS_NTFY_SERVER": "http://" + addr, "ALERTS_NTFY_TOPIC": "test-topic"})
	if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
		t.Fatal("start failed")
	}
	now := time.Now().In(market.Exchange)
	evening := time.Date(now.Year(), now.Month(), now.Day(), 17, 5, 0, 0, market.Exchange)
	date := market.ExchangeDate(evening)
	if err := a.db.Market().ReplaceSessions(ctx, date, date, []market.Session{{Date: date, Open: evening.Add(-7 * time.Hour), Close: evening.Add(-time.Hour)}}, now); err != nil {
		t.Fatal(err)
	}
	if done, err := a.summaryStep(ctx, evening); done || err == nil {
		t.Fatalf("offline: done %v, %v", done, err)
	}
	if l, err = net.Listen("tcp", addr); err != nil {
		t.Fatal(err)
	}
	var pictures atomic.Int32
	srv := &http.Server{Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := png.Decode(r.Body); err == nil && r.Header.Get("Filename") != "" {
			pictures.Add(1)
		}
	})}
	go func() { _ = srv.Serve(l) }()
	defer srv.Close()
	if done, err := a.summaryStep(ctx, evening.Add(20*time.Minute)); !done || err != nil || pictures.Load() != 1 {
		t.Fatalf("online again: done %v, %v, %d pictures", done, err, pictures.Load())
	}
}

type fakeMessages struct {
	errs  []error // of the next tries
	names []string
	on    func() // during a send
}

func (f *fakeMessages) Send(_ context.Context, name string, png []byte, _ time.Time) error {
	if len(png) == 0 {
		name = "no picture"
	}
	f.names = append(f.names, name)
	if f.on != nil {
		f.on()
	}
	if len(f.errs) == 0 {
		return nil
	}
	err := f.errs[0]
	f.errs = f.errs[1:]
	return err
}

func TestDailySummaryIMessage(t *testing.T) {
	ctx := context.Background()
	down := io.ErrUnexpectedEOF
	for _, c := range []struct {
		name     string
		errs     []error
		tries    int
		done     bool // at the first try
		problems int
	}{{"sent", nil, 1, true, 0}, {"outage", []error{down, down}, 3, false, 0},
		{"never", slices.Repeat([]error{down}, 20), summaryTries, false, 1},
		{"unknown", []error{imessage.ErrUnknown}, 1, true, 1}, {"not allowed", []error{imessage.ErrNotAllowed}, 1, true, 1}} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			f := &fakeMessages{errs: c.errs}
			a, evening, date := messageApp(t, f)
			if done, _ := a.summaryStep(ctx, evening); done != c.done {
				t.Fatalf("first try: done %v", done)
			}
			for i := range 40 {
				_, _ = a.summaryStep(ctx, evening.Add(time.Duration(i)*5*time.Minute))
			}
			if len(f.names) != c.tries || f.names[0] != "daily-summary-"+date {
				t.Errorf("sent %q", f.names)
			}
			summaries, problems := 0, 0
			for _, x := range a.alerts.Since(0) {
				if x.Title == "Daily summary card not confirmed" {
					problems++
				} else if x.Kind == "daily_summary" {
					summaries++
				}
			}
			if summaries != 1 || problems != c.problems {
				t.Errorf("%d summaries and %d problems shown on this computer", summaries, problems)
			}
		})
	}
}

// messageApp is an app with a trading run on a trading day, just after 17:00.
func messageApp(t *testing.T, f *fakeMessages) (a *App, evening time.Time, date string) {
	t.Helper()
	a = newTestApp(t, nil)
	a.messages = f
	if code, _, _ := call(t, a, "POST", "/api/v1/simulation/start", "tok", ""); code != http.StatusCreated {
		t.Fatal("start failed")
	}
	now := time.Now().In(market.Exchange)
	evening = time.Date(now.Year(), now.Month(), now.Day(), 17, 5, 0, 0, market.Exchange)
	date = market.ExchangeDate(evening)
	if err := a.db.Market().ReplaceSessions(context.Background(), date, date, []market.Session{{Date: date, Open: evening.Add(-7 * time.Hour), Close: evening.Add(-time.Hour)}}, now); err != nil {
		t.Fatal(err)
	}
	return a, evening, date
}

func problems(a *App) (n int) {
	for _, x := range a.alerts.Since(0) {
		if x.Title == "Daily summary card not confirmed" {
			n++
		}
	}
	return n
}

// The app stops while the card is on its way: it is not sent again after the
// restart, and one alert says that it is not confirmed.
func TestDailySummaryIMessageInterrupted(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	f := &fakeMessages{errs: []error{imessage.ErrUnknown}, on: stop}
	a, evening, _ := messageApp(t, f)
	if done, err := a.summaryStep(ctx, evening); done || err == nil || problems(a) != 0 {
		t.Fatalf("stopping: done %v, %v", done, err)
	}
	a.summaryDone, a.messageDone, a.messageRetry = "", "", phoneRetry{} // a restart knows only the database
	for range 3 {
		if done, err := a.summaryStep(context.Background(), evening.Add(5*time.Minute)); !done || err != nil {
			t.Fatalf("restarted: done %v, %v", done, err)
		}
	}
	if len(f.names) != 1 || problems(a) != 1 {
		t.Errorf("%d cards, %d problems", len(f.names), problems(a))
	}
}

// When the day sent cannot be stored, nothing is sent twice.
func TestDailySummaryNotStored(t *testing.T) {
	ctx := context.Background()
	f := &fakeMessages{}
	a, evening, _ := messageApp(t, f)
	f.on = func() { // from now on every write of a setting fails
		if _, err := a.db.Exec(`CREATE TRIGGER no_write BEFORE INSERT ON application_settings BEGIN SELECT RAISE(ABORT, 'disk full'); END`); err != nil {
			t.Error(err)
		}
	}
	if _, err := a.summaryStep(ctx, evening); err == nil {
		t.Fatal("the write did not fail")
	}
	for i := range 5 {
		if done, err := a.summaryStep(ctx, evening.Add(time.Duration(i+1)*20*time.Minute)); !done || err != nil {
			t.Fatalf("done %v, %v", done, err)
		}
	}
	if len(f.names) != 1 {
		t.Errorf("%d cards", len(f.names))
	}
}

// Late in the evening there is no time for all tries; the alert still comes.
func TestDailySummaryIMessageLate(t *testing.T) {
	f := &fakeMessages{errs: slices.Repeat([]error{io.ErrUnexpectedEOF}, 20)}
	a, evening, date := messageApp(t, f)
	for at := evening.Add(6 * time.Hour); market.ExchangeDate(at) == date; at = at.Add(summaryTick) {
		_, _ = a.summaryStep(context.Background(), at)
	}
	if len(f.names) < 2 || len(f.names) >= summaryTries || problems(a) != 1 {
		t.Errorf("%d tries, %d problems", len(f.names), problems(a))
	}
}

func TestDailySummaryIMessageNoCard(t *testing.T) {
	f := &fakeMessages{}
	a, evening, date := messageApp(t, f)
	if done, err := a.messageSummary(context.Background(), date, nil, false, evening); !done || err != nil || len(f.names) != 0 || problems(a) != 1 {
		t.Errorf("done %v, %v, %d cards, %d problems", done, err, len(f.names), problems(a))
	}
}

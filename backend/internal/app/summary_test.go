package app

import (
	"bytes"
	"context"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	step(at(23, 21), true, false, 3)
	if len(a.alerts.Since(0)) != shown {
		t.Error("the retry was shown again on this computer")
	}
	p := got[2]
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
	if rs, _, _, _ = a.summaryOf(ctx, "2099-01-02"); len(rs) != 0 {
		t.Errorf("ended before: %+v", rs)
	}
}

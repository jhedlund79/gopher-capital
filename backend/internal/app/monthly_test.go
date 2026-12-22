package app

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/daily"
	"github.com/jhedlund79/microtrader-ai/backend/internal/market"
	"github.com/jhedlund79/microtrader-ai/backend/internal/storage"
)

func TestMonthlyDue(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2027, 1, d, h, 30, 0, 0, market.Exchange) }
	for _, c := range []struct {
		now  time.Time
		want string
	}{{at(1, 9), ""}, {at(1, 10), "2026-12"}, {at(31, 12), "2026-12"}, {at(1, 23), ""}} {
		if got, _ := monthlyDue(c.now); got != c.want {
			t.Errorf("%s: %q, want %q", c.now, got, c.want)
		}
	}
	if got, _ := monthlyDue(time.Date(2027, 3, 31, 12, 0, 0, 0, market.Exchange)); got != "2027-02" {
		t.Errorf("31 March: %q", got)
	}
}

func TestMonthlyReportIsSentOnceAndRetried(t *testing.T) {
	ctx := context.Background()
	var got []string
	status := http.StatusBadGateway
	ntfy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Header.Get("Title")+"\n"+string(b))
		w.WriteHeader(status)
	}))
	defer ntfy.Close()

	path := filepath.Join(t.TempDir(), "m.db")
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(market.Exchange)
	first := time.Date(now.Year(), now.Month(), 1, 10, 0, 0, 0, market.Exchange)
	month := first.AddDate(0, -1, 0).Format("2006-01")
	paper := `{"rule":"rotation","capital_cents":100000,"last_date":"` + month + `-15","points":[{"date":"` + month + `-15","value_cents":102000,"benchmark_cents":101000}]}`
	if err := db.Daily().SaveDaily(ctx, "paper", []byte(paper), now); err != nil {
		t.Fatal(err)
	}
	db.Close()
	a := newTestApp(t, map[string]string{"DATABASE_PATH": path, "ALERTS_NTFY_SERVER": ntfy.URL, "ALERTS_NTFY_TOPIC": "test-topic"})

	if ok, err := a.monthlyStep(ctx, first); ok || err == nil || len(got) != 1 {
		t.Fatalf("push refused: done %v err %v, %d sent", ok, err, len(got))
	}
	status = http.StatusOK
	shown := len(a.alerts.Since(0))
	if ok, err := a.monthlyStep(ctx, first); !ok || err != nil || len(got) != 2 {
		t.Fatalf("retry: done %v err %v, %d sent", ok, err, len(got))
	}
	if n := len(a.alerts.Since(0)); n != shown {
		t.Fatalf("the retry showed the report again on this computer: %d alerts, want %d", n, shown)
	}
	a.buildAlerts()
	if ok, _ := a.monthlyStep(ctx, first); !ok || len(got) != 2 {
		t.Fatal("sent twice")
	}
	if !strings.Contains(got[1], "report") || !strings.Contains(got[1], daily.Rules[0].Name+"): +2.0%, now $1020.00. SPY +1.0%.") {
		t.Fatalf("push: %s", got[1])
	}
	code, _, body := call(t, a, "GET", "/api/v1/reports/monthly", "", "")
	if code != 200 || !strings.Contains(body, `"month":"`+month+`"`) || !strings.Contains(body, `"sent_at"`) || !strings.Contains(body, `"phone":true`) {
		t.Fatalf("list: %d %s", code, body)
	}
	if code, _, body := call(t, a, "POST", "/api/v1/reports/monthly/send", "tok", ""); code != http.StatusConflict {
		t.Fatalf("nothing this month: %d %s", code, body)
	}
}

func TestLiveMonths(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, filepath.Join(t.TempDir(), "l.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{db: db}
	for _, e := range [][2]string{{"live_armed", "2026-11-10T15:00:00.000Z"}, {"live_disarmed", "2026-11-28T15:00:00.000Z"}, {"live_armed", "2027-01-01T04:30:00.000Z"}} {
		if _, err := db.ExecContext(ctx, `INSERT INTO audit_events (category, action, occurred_at) VALUES ('live', ?, ?)`, e[0], e[1]); err != nil {
			t.Fatal(err)
		}
	}
	// The last one was still December 31 in New York.
	for month, want := range map[string]bool{"2026-10": false, "2026-11": true, "2026-12": true, "2027-02": true} {
		if got, err := a.liveIn(ctx, month); err != nil || got != want {
			t.Errorf("%s: %v %v", month, got, err)
		}
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM audit_events WHERE occurred_at > '2027'`); err != nil {
		t.Fatal(err)
	}
	if got, err := a.liveIn(ctx, "2026-12"); err != nil || got {
		t.Errorf("disarmed in November: %v %v", got, err)
	}
}

func TestMonthlyReportWaitsForRunningPortfolio(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "m.db")
	db, err := storage.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	first := time.Date(2026, 12, 1, 10, 0, 0, 0, market.Exchange)
	paper := `{"rule":"trend","active":true,"capital_cents":100000,"last_date":"2026-11-27","points":[{"date":"2026-11-27","value_cents":102000,"benchmark_cents":101000}]}`
	if err := db.Daily().SaveDaily(ctx, "paper", []byte(paper), first); err != nil {
		t.Fatal(err)
	}
	db.Close()
	a := newTestApp(t, map[string]string{"DATABASE_PATH": path})
	if m, ok, err := a.MonthlyReport(ctx, "2026-11", "2026-11-30"); ok || err != nil || !strings.Contains(m.Text, "Only through 2026-11-27") {
		t.Fatalf("stale portfolio counted as up to date (%v): %s", err, m.Text)
	}
	a.monthlySince = first.AddDate(0, 0, 9) // the Mac was off until the 10th
	if done, err := a.monthlyStep(ctx, a.monthlySince.Add(time.Hour)); done || err != nil {
		t.Fatalf("sent before the portfolio could catch up: %v", err)
	}
	if done, err := a.monthlyStep(ctx, a.monthlySince.Add(25*time.Hour)); !done || err != nil {
		t.Fatalf("never sent: %v", err)
	}
	if _, ok, err := a.MonthlyReport(ctx, "2026-11", "2026-11-27"); !ok || err != nil {
		t.Fatalf("up to date: %v %v", ok, err)
	}
}

package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jhedlund79/gopher-capital/backend/internal/broker/alpacapaper"
)

// After a restart the stream needs a moment to connect. That must not alert,
// but a stream that stays down must.
func TestStartupCheckWaitsForTradeStream(t *testing.T) {
	for _, tc := range []struct {
		name   string
		accept bool
		wait   time.Duration
		alerts int
	}{
		{"connects late", true, 10 * time.Second, 0},
		{"stays down", false, 500 * time.Millisecond, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !tc.accept {
					http.Error(w, "down", http.StatusServiceUnavailable)
					return
				}
				time.Sleep(300 * time.Millisecond)
				c, err := websocket.Accept(w, r, nil)
				if err != nil {
					return
				}
				defer c.CloseNow()
				if _, _, err := c.Read(r.Context()); err != nil {
					return
				}
				_ = c.Write(r.Context(), websocket.MessageBinary, []byte(`{"stream":"authorization","data":{"status":"authorized"}}`))
				for {
					if _, _, err := c.Read(r.Context()); err != nil {
						return
					}
				}
			}))
			defer srv.Close()
			a := newTestApp(t, nil)
			ts, err := alpacapaper.NewTradeStream(alpacapaper.StreamConfig{KeyID: "k", SecretKey: "s", URL: "ws" + strings.TrimPrefix(srv.URL, "http")}, nil)
			if err != nil {
				t.Fatal(err)
			}
			a.tradeStream, a.ops.streamWait = ts, tc.wait
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan struct{})
			go ts.Run(ctx)
			go func() { defer close(done); a.opsLoop(ctx) }()
			defer func() { cancel(); <-done }()

			checked := false
			for end := time.Now().Add(20 * time.Second); !checked && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
				a.ops.mu.Lock()
				for _, c := range a.ops.checks {
					if c.Name == "trade_stream" {
						checked = true
						if c.OK != tc.accept {
							t.Errorf("check: %+v", c)
						}
					}
				}
				a.ops.mu.Unlock()
			}
			if !checked {
				t.Fatal("the stream was never checked")
			}
			// The alerts go out right after the checks are stored.
			n := 0
			for end := time.Now().Add(2 * time.Second); time.Now().Before(end) && n == 0; time.Sleep(50 * time.Millisecond) {
				if err := a.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details LIKE '%Self-check: trade_stream%'`).Scan(&n); err != nil {
					t.Fatal(err)
				}
			}
			if n != tc.alerts {
				t.Fatalf("%d alerts, want %d", n, tc.alerts)
			}
		})
	}
}

// Stopping the app while it still waits for the stream is not a problem to
// report.
func TestStopWhileWaitingForTradeStreamDoesNotAlert(t *testing.T) {
	a := newTestApp(t, nil)
	ts, err := alpacapaper.NewTradeStream(alpacapaper.StreamConfig{KeyID: "k", SecretKey: "s", URL: "ws://127.0.0.1:1/stream"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	a.tradeStream = ts // never started, so it never connects
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); a.opsLoop(ctx) }()
	time.Sleep(200 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the loop did not stop")
	}
	var n int
	if err := a.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details LIKE '%Self-check:%'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("%d alerts while stopping, %v", n, err)
	}
}

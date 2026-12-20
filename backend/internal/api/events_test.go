package api

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jhedlund79/microtrader-ai/backend/internal/events"
	"github.com/jhedlund79/microtrader-ai/backend/internal/leaderboard"
)

// readEvent reads one SSE frame and returns its event name and data.
func readEvent(t *testing.T, r *bufio.Reader) (string, string) {
	t.Helper()
	var name, data string
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("read: %v", err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case line == "":
			if name != "" || data != "" {
				return name, data
			}
		case strings.HasPrefix(line, "event: "):
			name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			data = strings.TrimPrefix(line, "data: ")
		}
	}
}

func TestEventStream(t *testing.T) {
	bus := events.New(1, 8)
	h := NewHandler(Options{Store: fakeStore{}, Events: &EventsOptions{Bus: bus, Heartbeat: 300 * time.Millisecond}})
	srv := httptest.NewUnstartedServer(h)
	// Shorter than the stream's life: the handler must lift both deadlines.
	srv.Config.ReadTimeout, srv.Config.WriteTimeout = 200*time.Millisecond, 200*time.Millisecond
	srv.Start()
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/events/stream", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	r := bufio.NewReader(resp.Body)
	if name, _ := readEvent(t, r); name != "hello" {
		t.Fatalf("first event %q", name)
	}
	bus.Publish(events.Signal, map[string]string{"symbol": "AAPL"})
	if name, data := readEvent(t, r); name != "signal" || !strings.Contains(data, `"symbol":"AAPL"`) {
		t.Fatalf("got %q %s", name, data)
	}
	// Past both server timeouts the stream is still alive (heartbeats).
	time.Sleep(500 * time.Millisecond)
	if name, _ := readEvent(t, r); name != "heartbeat" {
		t.Fatalf("want heartbeat, got %q", name)
	}
	bus.Publish(events.Fill, nil)
	for {
		if name, _ := readEvent(t, r); name == "fill" {
			break
		} else if name != "heartbeat" {
			t.Fatalf("unexpected %q", name)
		}
	}

	// The subscriber limit is enforced.
	resp2, err := http.Get(srv.URL + "/api/v1/events/stream")
	if err != nil {
		t.Fatal(err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusServiceUnavailable || resp2.Header.Get("Retry-After") == "" {
		t.Fatalf("second subscriber: %d", resp2.StatusCode)
	}

	// Disconnecting frees the slot.
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for bus.Subscribers() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("subscription not released")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestEventStreamEndsWhenBusCloses(t *testing.T) {
	bus := events.New(2, 8)
	h := NewHandler(Options{Store: fakeStore{}, Events: &EventsOptions{Bus: bus}})
	srv := httptest.NewServer(h)
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/api/v1/events/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	r := bufio.NewReader(resp.Body)
	readEvent(t, r)
	bus.Close()
	done := make(chan struct{})
	go func() {
		for {
			if _, err := r.ReadString('\n'); err != nil {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("stream did not end")
	}
}

func TestEventStreamNotRegisteredWithoutBus(t *testing.T) {
	h := NewHandler(Options{Store: fakeStore{}})
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/events/stream", nil))
	if rr.Code != http.StatusNotFound {
		t.Fatalf("code %d", rr.Code)
	}
}

func TestLeaderboardEndpoint(t *testing.T) {
	var gotDays int
	h := NewHandler(Options{Store: fakeStore{}, Leaderboard: &LeaderboardOptions{Board: func(_ context.Context, days int) (leaderboard.Board, error) {
		gotDays = days
		return leaderboard.Board{Models: []leaderboard.ModelScore{{Model: "m"}}}, nil
	}}})
	for _, c := range []struct {
		q    string
		code int
		days int
	}{{"", 200, 30}, {"?days=7", 200, 7}, {"?days=0", 400, 0}, {"?days=x", 400, 0}, {"?days=400", 400, 0}} {
		gotDays = 0
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/api/v1/ai/leaderboard"+c.q, nil))
		if rr.Code != c.code || gotDays != c.days {
			t.Errorf("%q: code %d days %d", c.q, rr.Code, gotDays)
		}
	}
}

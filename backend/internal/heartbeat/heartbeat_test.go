package heartbeat

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPingerHealthyAndUnhealthy(t *testing.T) {
	var mu sync.Mutex
	var paths, bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, string(b))
		mu.Unlock()
	}))
	defer srv.Close()

	healthy := true
	health := func(context.Context) Health {
		if healthy {
			return Health{OK: true}
		}
		return Health{Problems: []string{"kill switch engaged"}}
	}
	p := NewPinger(PingerConfig{URL: srv.URL + "/ping", FailURL: srv.URL + "/ping/fail"}, health)
	p.Beat(context.Background())
	healthy = false
	p.Beat(context.Background())
	if got := strings.Join(paths, ","); got != "/ping,/ping/fail" {
		t.Fatalf("paths = %s", got)
	}
	if bodies[0] != "ok" || bodies[1] != "kill switch engaged" {
		t.Fatalf("bodies = %q", bodies)
	}
	if st := p.Status(); st.Healthy || !st.LastOK || st.Summary != "kill switch engaged" {
		t.Fatalf("status = %+v", st)
	}

	// Without a fail URL an unhealthy app withholds the ping.
	p2 := NewPinger(PingerConfig{URL: srv.URL + "/ping"}, health)
	p2.Beat(context.Background())
	if len(paths) != 2 {
		t.Fatalf("unhealthy ping without fail URL was sent: %v", paths)
	}
	if st := p2.Status(); st.LastPing != nil || st.Error == "" {
		t.Fatalf("status = %+v", st)
	}
}

func TestPingerDisabled(t *testing.T) {
	called := false
	p := NewPinger(PingerConfig{}, func(context.Context) Health { called = true; return Health{OK: true} })
	p.Beat(context.Background())
	p.Run(context.Background()) // returns at once
	if called || p.Status().Enabled {
		t.Fatal("disabled pinger did work")
	}
}

func TestPingerErrorHidesURL(t *testing.T) {
	p := NewPinger(PingerConfig{URL: "http://127.0.0.1:1/secret-check-id", Client: &http.Client{Timeout: time.Second}},
		func(context.Context) Health { return Health{OK: true} })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p.Beat(ctx)
	st := p.Status()
	if st.LastOK || st.Error == "" || strings.Contains(st.Error, "secret-check-id") {
		t.Fatalf("status = %+v", st)
	}
}

func TestParseCommand(t *testing.T) {
	const s = "correct-horse-battery"
	cases := []struct {
		in      string
		ok      bool
		flatten bool
	}{
		{"kill " + s, true, false},
		{"KILL " + s, true, false},
		{"stop " + s, true, false},
		{"flatten " + s, true, true},
		{"  flatten   " + s + "  ", true, true},
		{"kill wrong", false, false},
		{"kill", false, false},
		{"release " + s, false, false},
		{"resume " + s, false, false},
		{"kill " + s + " now", false, false},
	}
	for _, c := range cases {
		cmd, ok := ParseCommand(c.in, s)
		if ok != c.ok || cmd.Flatten != c.flatten {
			t.Errorf("%q: ok=%v flatten=%v", c.in, ok, cmd.Flatten)
		}
	}
	if _, ok := ParseCommand("kill ", ""); ok {
		t.Error("empty secret accepted")
	}
}

func TestRemoteKillActsOnlyOnNewValidCommands(t *testing.T) {
	start := time.Unix(1_800_000_000, 0)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/topic-abc/json" || r.URL.Query().Get("since") != fmt.Sprint(start.Unix()) {
			http.Error(w, "bad", 400)
			return
		}
		lines := []string{
			`{"event":"open"}`,
			fmt.Sprintf(`{"event":"message","time":%d,"message":"kill s3cret"}`, start.Unix()-10), // old: ignored
			fmt.Sprintf(`{"event":"message","time":%d,"message":"kill wrong"}`, start.Unix()+1),
			fmt.Sprintf(`{"event":"message","time":%d,"message":"release s3cret"}`, start.Unix()+2),
			fmt.Sprintf(`{"event":"message","time":%d,"message":"flatten s3cret"}`, start.Unix()+3),
			`{"event":"keepalive"}`,
		}
		for _, l := range lines {
			fmt.Fprintln(w, l)
		}
	}))
	defer srv.Close()

	var got []KillCommand
	rk := NewRemoteKill(RemoteKillConfig{Server: srv.URL, Topic: "topic-abc", Secret: "s3cret"},
		func(_ context.Context, c KillCommand, _ string) error { got = append(got, c); return nil })
	rk.now = func() time.Time { return start }
	newest, err := rk.listen(context.Background(), start.Unix())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || !got[0].Flatten {
		t.Fatalf("commands = %+v", got)
	}
	if newest != start.Unix()+3 {
		t.Fatalf("newest = %d", newest)
	}
	if st := rk.Status(); st.LastCommand == nil || !st.Enabled {
		t.Fatalf("status = %+v", st)
	}
}

func TestRemoteKillDisabledWithoutSecret(t *testing.T) {
	rk := NewRemoteKill(RemoteKillConfig{Server: "https://ntfy.sh", Topic: "x"}, nil)
	if rk.Enabled() {
		t.Fatal("enabled without secret")
	}
	rk.Run(context.Background()) // returns at once
}

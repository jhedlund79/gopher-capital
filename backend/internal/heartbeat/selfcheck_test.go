package heartbeat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestClockSkew(t *testing.T) {
	remote := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Date", remote.Format(http.TimeFormat))
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	local := remote.Add(30*time.Second + 500*time.Millisecond)
	skew, err := ClockSkew(context.Background(), srv.Client(), srv.URL, func() time.Time { return local })
	if err != nil {
		t.Fatal(err)
	}
	if skew != 30*time.Second {
		t.Fatalf("skew = %v", skew)
	}
}

func TestFreeDiskMB(t *testing.T) {
	mb, err := FreeDiskMB(t.TempDir())
	if err != nil || mb <= 0 {
		t.Fatalf("free = %d, %v", mb, err)
	}
}

func TestSleepDetector(t *testing.T) {
	var s SleepDetector
	base := time.Now()
	if s.Observe(base, time.Minute) != nil {
		t.Fatal("first tick reported sleep")
	}
	// Normal tick: wall and monotonic advance together.
	if s.Observe(base.Add(time.Minute), time.Minute) != nil {
		t.Fatal("normal tick reported sleep")
	}
	// Simulate a 20-minute sleep: the monotonic clock advanced one minute
	// while the wall clock advanced twenty.
	now := time.Now()
	s.lastMono = now.Add(-time.Minute)
	s.lastWall = now.Round(0).Add(-20 * time.Minute)
	g := s.Observe(now, 5*time.Minute)
	if g == nil || g.Duration != 19*time.Minute {
		t.Fatalf("gap = %+v", g)
	}
	if s.Last() == nil {
		t.Fatal("Last not kept")
	}
}

func TestParsePmset(t *testing.T) {
	out := `System-wide power settings:
Currently in use:
 standby              0
 Sleep On Power Button 1
 autorestart          1
 hibernatemode        3
 powernap             1
 disksleep            10
 sleep                0 (sleep prevented by caffeinate)
 displaysleep         10
`
	ps := ParsePmset(out)
	if !ps.Known || ps.SystemSleepMinutes != 0 || !ps.AutoRestart {
		t.Fatalf("%+v", ps)
	}
	if ps := ParsePmset(" sleep 1\n autorestart 0\n"); ps.SystemSleepMinutes != 1 || ps.AutoRestart {
		t.Fatalf("%+v", ps)
	}
}

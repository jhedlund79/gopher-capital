package heartbeat

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Check is one self-check line.
type Check struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
	// Critical checks make the app unhealthy (the heartbeat reports them).
	Critical bool `json:"critical"`
}

// ClockSkew compares the local clock with the Date header of an HTTPS
// server (GET; any status is fine). The Date header has one-second
// resolution, so skews under about two seconds are noise.
func ClockSkew(ctx context.Context, client *http.Client, url string, now func() time.Time) (time.Duration, error) {
	if client == nil {
		client = &http.Client{Timeout: 10 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return 0, err
	}
	before := now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, redact(err)
	}
	after := now()
	resp.Body.Close()
	d := resp.Header.Get("Date")
	if d == "" {
		return 0, fmt.Errorf("no Date header")
	}
	remote, err := http.ParseTime(d)
	if err != nil {
		return 0, err
	}
	mid := before.Add(after.Sub(before) / 2)
	// The header truncates to the second: compare against the middle of
	// that second.
	return mid.Sub(remote.Add(500 * time.Millisecond)), nil
}

// FreeDiskMB returns the free space available to this user on the volume
// holding path.
func FreeDiskMB(path string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, err
	}
	return int64(uint64(st.Bavail) * uint64(st.Bsize) / (1 << 20)), nil //nolint:unconvert // Bsize is uint32 on darwin
}

// SleepDetector notices when the computer was suspended: wall-clock time
// jumps ahead of the monotonic clock while the process is frozen.
type SleepDetector struct {
	mu        sync.Mutex
	lastWall  time.Time
	lastMono  time.Time
	LastSleep *SleepGap
}

// SleepGap is a detected suspension.
type SleepGap struct {
	Ended    time.Time     `json:"ended"`
	Duration time.Duration `json:"duration_ns"`
}

// Observe records a tick. It returns the gap when the wall clock advanced
// at least threshold more than the monotonic clock since the last tick.
func (s *SleepDetector) Observe(now time.Time, threshold time.Duration) *SleepGap {
	s.mu.Lock()
	defer s.mu.Unlock()
	wall := now.Round(0) // strip monotonic reading
	defer func() { s.lastWall, s.lastMono = wall, now }()
	if s.lastWall.IsZero() {
		return nil
	}
	wallD := wall.Sub(s.lastWall)
	monoD := now.Sub(s.lastMono) // uses monotonic readings when both have them
	if gap := wallD - monoD; gap >= threshold {
		g := &SleepGap{Ended: wall.UTC(), Duration: gap}
		s.LastSleep = g
		return g
	}
	return nil
}

// Last returns the last detected sleep.
func (s *SleepDetector) Last() *SleepGap {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.LastSleep
}

// PowerSettings is what matters from `pmset -g` for unattended running.
type PowerSettings struct {
	SystemSleepMinutes int  `json:"system_sleep_minutes"` // 0 = never
	AutoRestart        bool `json:"autorestart"`          // restart after power loss
	Known              bool `json:"known"`
}

// ParsePmset reads the active profile printed by `pmset -g`.
func ParsePmset(out string) PowerSettings {
	ps := PowerSettings{SystemSleepMinutes: -1}
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "sleep":
			if n, err := strconv.Atoi(f[1]); err == nil {
				ps.SystemSleepMinutes, ps.Known = n, true
			}
		case "autorestart":
			ps.AutoRestart = f[1] == "1"
		}
	}
	return ps
}

// ReadPowerSettings runs `pmset -g` on macOS (Known=false elsewhere).
func ReadPowerSettings(ctx context.Context) PowerSettings {
	if runtime.GOOS != "darwin" {
		return PowerSettings{SystemSleepMinutes: -1}
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "/usr/bin/pmset", "-g").Output()
	if err != nil {
		return PowerSettings{SystemSleepMinutes: -1}
	}
	return ParsePmset(string(out))
}

// Caffeinated reports whether this process runs under caffeinate (the
// launchd agent starts it that way), which keeps the Mac awake.
func Caffeinated(ctx context.Context, ppid int) bool {
	if runtime.GOOS != "darwin" || ppid <= 1 {
		return false
	}
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "/bin/ps", "-o", "comm=", "-p", strconv.Itoa(ppid)).Output()
	if err != nil {
		return false
	}
	return strings.HasSuffix(strings.TrimSpace(string(out)), "caffeinate")
}

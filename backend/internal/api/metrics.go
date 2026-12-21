package api

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// Metrics counts API requests, server errors and latency over a rolling
// window of the most recent requests (for the ops health view). The
// live event stream is excluded: it is one long request by design.
type Metrics struct {
	mu      sync.Mutex
	started time.Time
	total   int64
	errors  int64
	ring    [512]sample
	n       int
	next    int
	lastErr *ErrorSample
}

type sample struct {
	at     time.Time
	dur    time.Duration
	status int
}

// ErrorSample is the newest 5xx response.
type ErrorSample struct {
	At     time.Time `json:"at"`
	Method string    `json:"method"`
	Path   string    `json:"path"`
	Status int       `json:"status"`
}

// MetricsView is the snapshot served in GET /api/v1/ops.
type MetricsView struct {
	Since        time.Time `json:"since"`
	Requests     int64     `json:"requests"`
	ServerErrors int64     `json:"server_errors"`
	// Recent covers the last Window requests.
	Window       int          `json:"window"`
	RecentErrors int          `json:"recent_errors"`
	P50Ms        float64      `json:"p50_ms"`
	P95Ms        float64      `json:"p95_ms"`
	MaxMs        float64      `json:"max_ms"`
	LastError    *ErrorSample `json:"last_error,omitempty"`
}

// NewMetrics starts counting now.
func NewMetrics(now time.Time) *Metrics { return &Metrics{started: now.UTC()} }

func (m *Metrics) record(r *http.Request, status int, d time.Duration, now time.Time) {
	if m == nil || strings.HasSuffix(r.URL.Path, "/events") {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total++
	if status >= 500 {
		m.errors++
		m.lastErr = &ErrorSample{At: now.UTC(), Method: r.Method, Path: r.URL.Path, Status: status}
	}
	m.ring[m.next] = sample{at: now, dur: d, status: status}
	m.next = (m.next + 1) % len(m.ring)
	if m.n < len(m.ring) {
		m.n++
	}
}

// Snapshot summarizes the counters.
func (m *Metrics) Snapshot() MetricsView {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := MetricsView{Since: m.started, Requests: m.total, ServerErrors: m.errors, Window: m.n, LastError: m.lastErr}
	if m.n == 0 {
		return v
	}
	ds := make([]float64, 0, m.n)
	for i := 0; i < m.n; i++ {
		s := m.ring[i]
		ds = append(ds, float64(s.dur.Microseconds())/1000)
		if s.status >= 500 {
			v.RecentErrors++
		}
	}
	sort.Float64s(ds)
	at := func(p float64) float64 { return ds[int(p*float64(len(ds)-1)+0.5)] }
	v.P50Ms, v.P95Ms, v.MaxMs = at(0.50), at(0.95), ds[len(ds)-1]
	return v
}

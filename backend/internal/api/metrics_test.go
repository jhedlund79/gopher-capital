package api

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestMetrics(t *testing.T) {
	now := time.Date(2026, 12, 21, 15, 0, 0, 0, time.UTC)
	m := NewMetrics(now)
	if v := m.Snapshot(); v.Window != 0 || v.P95Ms != 0 {
		t.Fatalf("%+v", v)
	}
	for i := 1; i <= 100; i++ {
		st := 200
		if i%25 == 0 {
			st = 500
		}
		m.record(httptest.NewRequest("GET", "/api/v1/simulation", nil), st, time.Duration(i)*time.Millisecond, now)
	}
	m.record(httptest.NewRequest("GET", "/api/v1/events", nil), 200, time.Hour, now) // stream: ignored
	v := m.Snapshot()
	if v.Requests != 100 || v.ServerErrors != 4 || v.RecentErrors != 4 || v.Window != 100 {
		t.Fatalf("%+v", v)
	}
	if v.P50Ms < 49 || v.P50Ms > 52 || v.P95Ms < 94 || v.P95Ms > 96 || v.MaxMs != 100 {
		t.Fatalf("latency %+v", v)
	}
	if v.LastError == nil || v.LastError.Status != 500 {
		t.Fatalf("last error %+v", v.LastError)
	}
	for range 600 { // ring wraps: only the newest 512 count
		m.record(httptest.NewRequest("GET", "/x", nil), 200, time.Millisecond, now)
	}
	if v := m.Snapshot(); v.Window != 512 || v.RecentErrors != 0 || v.ServerErrors != 4 {
		t.Fatalf("wrapped %+v", v)
	}
}

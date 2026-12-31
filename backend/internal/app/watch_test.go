package app

import (
	"testing"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/market"
)

// The poller rests until the open, so the last sync is always old then. That
// must not alert; a sync that stays away must.
func TestSyncAgeCountsFromTheOpen(t *testing.T) {
	open := time.Date(2026, 12, 31, 14, 30, 0, 0, time.UTC)
	s := market.Session{Open: open, Close: open.Add(6*time.Hour + 30*time.Minute)}
	for _, tc := range []struct {
		name          string
		finished, now time.Duration // from the open
		want          time.Duration
	}{
		{"just opened", -10 * time.Minute, 12 * time.Second, 12 * time.Second},
		{"never synced since the open", -10 * time.Minute, 5 * time.Minute, 5 * time.Minute},
		{"synced since the open", time.Hour, time.Hour + 30*time.Second, 30 * time.Second},
	} {
		if got := syncAge(open.Add(tc.finished), open.Add(tc.now), s); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

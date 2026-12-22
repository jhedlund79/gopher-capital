package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jhedlund79/gopher-capital/backend/internal/events"
)

// EventsOptions configures GET /api/v1/events/stream.
type EventsOptions struct {
	Bus *events.Bus
	// Heartbeat is how often an idle stream sends a heartbeat event
	// (default 15s) so the dashboard can detect a dead connection.
	Heartbeat time.Duration
}

func (s *server) registerEvents(mux *http.ServeMux) {
	if s.o.Events == nil || s.o.Events.Bus == nil {
		return
	}
	mux.HandleFunc("GET /api/v1/events/stream", s.eventStream)
}

// eventStream serves live events as text/event-stream. It is read-only:
// events only tell the dashboard what changed so it can refresh the
// regular (polled) endpoints right away.
func (s *server) eventStream(w http.ResponseWriter, r *http.Request) {
	sub, err := s.o.Events.Bus.Subscribe()
	if err != nil {
		code := http.StatusServiceUnavailable
		if errors.Is(err, events.ErrTooManySubscribers) {
			w.Header().Set("Retry-After", "10")
		}
		writeError(w, code, err.Error())
		return
	}
	defer sub.Close()

	rc := http.NewResponseController(w)
	// A stream lives longer than the server's read/write timeouts.
	_ = rc.SetReadDeadline(time.Time{})
	_ = rc.SetWriteDeadline(time.Time{})

	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("Connection", "keep-alive")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	hb := s.o.Events.Heartbeat
	if hb <= 0 {
		hb = 15 * time.Second
	}
	write := func(id uint64, typ events.Type, data any) bool {
		// Each write gets its own deadline so a stuck client is dropped.
		_ = rc.SetWriteDeadline(time.Now().Add(10 * time.Second))
		b, err := json.Marshal(data)
		if err != nil {
			b = []byte("{}")
		}
		if id > 0 {
			if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
				return false
			}
		}
		if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", typ, b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}

	if _, err := fmt.Fprintf(w, "retry: 3000\n\n"); err != nil {
		return
	}
	if !write(0, "hello", map[string]any{"time": s.o.Now().UTC(), "heartbeat_seconds": int(hb / time.Second)}) {
		return
	}
	t := time.NewTicker(hb)
	defer t.Stop()
	var reported uint64
	for {
		select {
		case <-r.Context().Done():
			return
		case ev, ok := <-sub.C:
			if !ok {
				return
			}
			if d := sub.Dropped(); d != reported {
				// Tell the client it missed events so it refreshes everything.
				reported = d
				if !write(0, "resync", map[string]any{"dropped": d}) {
					return
				}
			}
			if !write(ev.ID, ev.Type, map[string]any{"time": ev.Time, "data": ev.Data}) {
				return
			}
		case now := <-t.C:
			if !write(0, "heartbeat", map[string]any{"time": now.UTC()}) {
				return
			}
		}
	}
}

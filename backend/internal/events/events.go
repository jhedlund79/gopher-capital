// Package events is a small in-process publish/subscribe bus for live
// dashboard updates (served as server-sent events by the API).
//
// Publishing never blocks: every subscriber has a bounded buffer and an
// event that does not fit is dropped for that subscriber (it is told via
// Dropped and the dashboard's polling catches up). The number of
// subscribers is bounded too. Payloads are small typed structs that never
// carry credentials or settings values.
package events

import (
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// Type names an event. The dashboard refreshes data by type.
type Type string

const (
	MarketSync      Type = "market.sync"      // a market data sync finished
	Signal          Type = "signal"           // a strategy signal was recorded and handled
	Fill            Type = "fill"             // a simulated order filled (entry)
	TradeClosed     Type = "trade.closed"     // a round trip closed
	Risk            Type = "risk"             // a risk event was recorded
	Session         Type = "session"          // the simulation session changed status
	Alert           Type = "alert"            // an alert was raised
	SettingsChanged Type = "settings.changed" // dashboard settings changed
	AIShadow        Type = "ai.shadow"        // a shadow model recorded a verdict
)

// Event is one published event.
type Event struct {
	ID   uint64    `json:"id"`
	Type Type      `json:"type"`
	Time time.Time `json:"time"`
	Data any       `json:"data,omitempty"`
}

// ErrTooManySubscribers is returned when the subscriber limit is reached.
var ErrTooManySubscribers = errors.New("too many live event subscribers")

// Bus fans events out to subscribers.
type Bus struct {
	maxSubs int
	buf     int
	now     func() time.Time

	mu     sync.Mutex
	nextID uint64
	subs   map[*Subscription]struct{}
	closed bool
}

// Subscription receives events on C until it is closed.
type Subscription struct {
	C       <-chan Event
	ch      chan Event
	bus     *Bus
	once    sync.Once
	dropped atomic.Uint64
}

// Dropped reports how many events did not fit in this subscriber's buffer.
func (s *Subscription) Dropped() uint64 { return s.dropped.Load() }

// Close unsubscribes; C is closed. Safe to call more than once.
func (s *Subscription) Close() {
	s.once.Do(func() {
		s.bus.mu.Lock()
		if _, ok := s.bus.subs[s]; ok {
			delete(s.bus.subs, s)
			close(s.ch)
		}
		s.bus.mu.Unlock()
	})
}

// New returns a bus allowing maxSubs subscribers with buf buffered events
// each (defaults 32 and 64).
func New(maxSubs, buf int) *Bus {
	if maxSubs <= 0 {
		maxSubs = 32
	}
	if buf <= 0 {
		buf = 64
	}
	return &Bus{maxSubs: maxSubs, buf: buf, now: time.Now, subs: map[*Subscription]struct{}{}}
}

// Subscribe registers a subscriber.
func (b *Bus) Subscribe() (*Subscription, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil, errors.New("event bus closed")
	}
	if len(b.subs) >= b.maxSubs {
		return nil, ErrTooManySubscribers
	}
	ch := make(chan Event, b.buf)
	s := &Subscription{C: ch, ch: ch, bus: b}
	b.subs[s] = struct{}{}
	return s, nil
}

// Subscribers returns the current number of subscribers.
func (b *Bus) Subscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Publish sends an event to every subscriber without blocking. A nil bus
// is a no-op so components can publish unconditionally.
func (b *Bus) Publish(t Type, data any) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.nextID++
	ev := Event{ID: b.nextID, Type: t, Time: b.now().UTC(), Data: data}
	for s := range b.subs {
		select {
		case s.ch <- ev:
		default:
			s.dropped.Add(1)
		}
	}
}

// Close closes every subscription and refuses new ones.
func (b *Bus) Close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return
	}
	b.closed = true
	for s := range b.subs {
		delete(b.subs, s)
		close(s.ch)
	}
}

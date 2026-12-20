package events

import (
	"errors"
	"sync"
	"testing"
)

func TestPublishFansOut(t *testing.T) {
	b := New(4, 8)
	s1, _ := b.Subscribe()
	s2, _ := b.Subscribe()
	b.Publish(Signal, map[string]string{"symbol": "AAPL"})
	for _, s := range []*Subscription{s1, s2} {
		ev := <-s.C
		if ev.Type != Signal || ev.ID != 1 || ev.Time.IsZero() {
			t.Fatalf("unexpected event %+v", ev)
		}
	}
	b.Publish(Fill, nil)
	if ev := <-s1.C; ev.ID != 2 {
		t.Fatalf("ids must increase, got %d", ev.ID)
	}
}

func TestSubscriberLimit(t *testing.T) {
	b := New(1, 1)
	s, err := b.Subscribe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Subscribe(); !errors.Is(err, ErrTooManySubscribers) {
		t.Fatalf("want ErrTooManySubscribers, got %v", err)
	}
	s.Close()
	s.Close() // idempotent
	if _, ok := <-s.C; ok {
		t.Fatal("channel must be closed")
	}
	if _, err := b.Subscribe(); err != nil {
		t.Fatalf("slot must be free after Close: %v", err)
	}
}

func TestSlowSubscriberDoesNotBlock(t *testing.T) {
	b := New(2, 2)
	slow, _ := b.Subscribe()
	for range 10 {
		b.Publish(Risk, nil) // must not block
	}
	if got := slow.Dropped(); got != 8 {
		t.Fatalf("dropped = %d, want 8", got)
	}
	if len(slow.C) != 2 {
		t.Fatalf("buffer = %d, want 2", len(slow.C))
	}
}

func TestNilBusAndClose(t *testing.T) {
	var nb *Bus
	nb.Publish(Alert, nil) // no panic
	b := New(2, 2)
	s, _ := b.Subscribe()
	b.Close()
	b.Close()
	if _, ok := <-s.C; ok {
		t.Fatal("subscription must be closed")
	}
	b.Publish(Alert, nil)
	s.Close()
	if _, err := b.Subscribe(); err == nil {
		t.Fatal("subscribe after close must fail")
	}
}

func TestConcurrentPublishSubscribe(t *testing.T) {
	b := New(8, 4)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				b.Publish(Signal, 1)
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 50 {
				s, err := b.Subscribe()
				if err != nil {
					continue
				}
				select {
				case <-s.C:
				default:
				}
				s.Close()
			}
		}()
	}
	wg.Wait()
	if b.Subscribers() != 0 {
		t.Fatalf("subscribers = %d", b.Subscribers())
	}
}

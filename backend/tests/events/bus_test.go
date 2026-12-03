package events_test

import (
	"sync"
	"testing"
	"time"

	"github.com/codecollab-co/dbview/core/events"
)

type ev struct {
	name string
	n    int
}

func (e ev) EventName() string { return e.name }

func recv(t *testing.T, ch <-chan events.Event) events.Event {
	t.Helper()
	select {
	case e := <-ch:
		return e
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
		return nil
	}
}

func TestSubscribeFiltersByName(t *testing.T) {
	bus := events.NewBus(8)
	onlyA, cancelA := bus.Subscribe("a")
	defer cancelA()
	all, cancelAll := bus.Subscribe()
	defer cancelAll()

	bus.Publish(ev{"b", 1})
	bus.Publish(ev{"a", 2})

	if got := recv(t, onlyA).(ev); got.name != "a" || got.n != 2 {
		t.Fatalf("filtered subscriber got %+v", got)
	}
	if got := recv(t, all).(ev); got.name != "b" {
		t.Fatalf("first event for all-subscriber: %+v", got)
	}
	if got := recv(t, all).(ev); got.name != "a" {
		t.Fatalf("second event for all-subscriber: %+v", got)
	}
}

func TestPublishNeverBlocksAndCountsDrops(t *testing.T) {
	bus := events.NewBus(2)
	_, cancel := bus.Subscribe()
	defer cancel()

	done := make(chan struct{})
	go func() {
		for i := 0; i < 10; i++ {
			bus.Publish(ev{"x", i})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Publish blocked on a full subscriber")
	}
	if got := bus.Dropped(); got != 8 {
		t.Fatalf("dropped = %d, want 8", got)
	}
}

func TestCancelClosesChannelAndIsIdempotent(t *testing.T) {
	bus := events.NewBus(1)
	ch, cancel := bus.Subscribe()
	cancel()
	cancel()
	if _, open := <-ch; open {
		t.Fatal("channel should be closed")
	}
	bus.Publish(ev{"x", 1}) // must not panic with no subscribers
}

func TestConcurrentPublishAndCancel(t *testing.T) {
	bus := events.NewBus(4)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for j := 0; j < 200; j++ {
				bus.Publish(ev{"x", j})
			}
		}()
		go func() {
			defer wg.Done()
			ch, cancel := bus.Subscribe("x")
			for j := 0; j < 20; j++ {
				select {
				case <-ch:
				default:
				}
			}
			cancel()
		}()
	}
	wg.Wait()
}

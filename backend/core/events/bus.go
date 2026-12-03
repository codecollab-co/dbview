// Package events is the in-process event bus between core services and the
// adapters (UI, runtime socket, MCP).
//
// Publishing never blocks. Each subscriber has a bounded queue; when it is
// full the event is dropped for that subscriber and counted. Row data is not
// sent through the bus (it is pulled), so a drop only loses a progress update.
package events

import (
	"sync"
	"sync/atomic"
)

// Event is anything published on the bus.
type Event interface {
	// EventName is the stable name used in the contract, e.g. "task.progress".
	EventName() string
}

// DefaultQueue is the per-subscriber queue length.
const DefaultQueue = 256

type subscriber struct {
	ch    chan Event
	names map[string]struct{} // empty means all events
}

// Bus fans events out to subscribers.
type Bus struct {
	mu      sync.RWMutex
	subs    map[*subscriber]struct{}
	queue   int
	dropped atomic.Uint64
}

// NewBus returns a bus whose subscribers each buffer queue events.
func NewBus(queue int) *Bus {
	if queue <= 0 {
		queue = DefaultQueue
	}
	return &Bus{subs: make(map[*subscriber]struct{}), queue: queue}
}

// Subscribe returns a channel of events with the given names (all events when
// none are given) and a cancel function that closes the channel.
func (b *Bus) Subscribe(names ...string) (<-chan Event, func()) {
	s := &subscriber{ch: make(chan Event, b.queue), names: make(map[string]struct{}, len(names))}
	for _, n := range names {
		s.names[n] = struct{}{}
	}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	cancel := func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.subs, s)
			b.mu.Unlock()
			close(s.ch)
		})
	}
	return s.ch, cancel
}

// Publish delivers e to every matching subscriber without blocking.
func (b *Bus) Publish(e Event) {
	name := e.EventName()
	b.mu.RLock()
	defer b.mu.RUnlock()
	for s := range b.subs {
		if len(s.names) > 0 {
			if _, ok := s.names[name]; !ok {
				continue
			}
		}
		select {
		case s.ch <- e:
		default:
			b.dropped.Add(1)
		}
	}
}

// Dropped returns how many deliveries were skipped because a queue was full.
func (b *Bus) Dropped() uint64 { return b.dropped.Load() }

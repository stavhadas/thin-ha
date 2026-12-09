package state

import (
	"sync"
	"sync/atomic"
)

// Event is something that happened: a state change, a registry change or an
// adapter event. Data holds the payload for Type (ws-protocol.md §4); for
// state_changed it is a State.
type Event struct {
	Type     string
	EntityID string // set for entity events
	Data     any
}

// Bus fans events out to subscribers. A subscriber has a bounded queue;
// publishing never blocks. A subscriber whose queue is full is dropped and
// its channel closed, with Overflowed set (ws-protocol.md §5: the client
// must resync). The bus is safe for concurrent use.
type Bus struct {
	mu   sync.Mutex
	subs map[*Sub]struct{}
}

// NewBus returns an empty bus.
func NewBus() *Bus {
	return &Bus{subs: map[*Sub]struct{}{}}
}

// Sub is one subscription.
type Sub struct {
	bus      *Bus
	ch       chan Event
	match    func(Event) bool
	overflow atomic.Bool
	closed   bool // guarded by bus.mu
}

// Subscribe adds a subscriber with a queue of size events. match selects
// events; nil means all.
func (b *Bus) Subscribe(size int, match func(Event) bool) *Sub {
	if size < 1 {
		size = 1
	}
	s := &Sub{bus: b, ch: make(chan Event, size), match: match}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s
}

// Publish delivers ev to every matching subscriber without blocking.
func (b *Bus) Publish(ev Event) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs {
		if s.match != nil && !s.match(ev) {
			continue
		}
		select {
		case s.ch <- ev:
		default:
			s.overflow.Store(true)
			b.drop(s)
		}
	}
}

// Len returns the number of subscribers.
func (b *Bus) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// drop removes s. The caller holds b.mu.
func (b *Bus) drop(s *Sub) {
	if s.closed {
		return
	}
	s.closed = true
	delete(b.subs, s)
	close(s.ch)
}

// C returns the event channel. It is closed by Close or on overflow.
func (s *Sub) C() <-chan Event { return s.ch }

// Overflowed reports whether the subscription was dropped because its
// queue was full.
func (s *Sub) Overflowed() bool { return s.overflow.Load() }

// Close ends the subscription. It is safe to call more than once.
func (s *Sub) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	s.bus.drop(s)
}

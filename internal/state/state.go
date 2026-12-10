// Package state holds the in-memory current state of every entity and the
// in-process event bus (FR-23, G-05, G-06).
//
// State lives only in RAM: nothing here writes to disk (G-07). Every change
// is published on the bus while the store's lock is held, so a subscriber
// that takes a snapshot with Subscribe sees each later change exactly once
// and in order.
package state

import (
	"maps"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// Common states (entity-model §3).
const (
	Unavailable = "unavailable"
	Unknown     = "unknown"
)

// EventStateChanged is the event type Apply and SetAvailable publish.
const EventStateChanged = "state_changed"

// State is the current state of one entity.
type State struct {
	EntityID string
	// State is a string, a float64 or nil. It is "unavailable" when the
	// entity is not available and "unknown" before the first report.
	State       any
	Attributes  map[string]any
	Available   bool
	LastChanged time.Time
	LastUpdated time.Time
}

// entry is what the store keeps; the reported value survives an outage.
type entry struct {
	value     any // nil until reported
	reported  bool
	attrs     map[string]any
	available bool
	changed   time.Time
	updated   time.Time
}

func (e *entry) view(id string) State {
	s := State{EntityID: id, State: e.value, Attributes: e.attrs, Available: e.available,
		LastChanged: e.changed, LastUpdated: e.updated}
	switch {
	case !e.available:
		s.State = Unavailable
	case !e.reported:
		s.State = Unknown
	}
	if s.Attributes == nil {
		s.Attributes = map[string]any{}
	}
	return s
}

// Store holds entity states. It is safe for concurrent use.
type Store struct {
	clk clock.Clock
	bus *Bus

	mu     sync.Mutex
	states map[string]*entry
}

// New returns an empty store that publishes on bus.
func New(clk clock.Clock, bus *Bus) *Store {
	return &Store{clk: clk, bus: bus, states: map[string]*entry{}}
}

// Ensure adds an entity with an unknown state if it isn't there yet.
func (s *Store) Ensure(id string, available bool) { s.EnsureWith(id, available, nil) }

// EnsureWith adds an entity with an unknown state and the given attributes
// (its fixed ones, such as a button's event_types) if it isn't there yet.
// The first report replaces them.
func (s *Store) EnsureWith(id string, available bool, attrs map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.states[id]; ok {
		return
	}
	now := s.clk.Now()
	s.states[id] = &entry{available: available, attrs: maps.Clone(attrs), changed: now, updated: now}
}

// Remove forgets an entity.
func (s *Store) Remove(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.states, id)
}

// Apply records a reported state and attributes (the full set, not a diff).
// It publishes a state_changed event and reports true only when something
// actually changed. Unknown entities are ignored.
func (s *Store) Apply(id string, value any, attrs map[string]any) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.states[id]
	if !ok {
		return State{}, false
	}
	stateChanged := !e.reported || !reflect.DeepEqual(e.value, value)
	if !stateChanged && maps.EqualFunc(e.attrs, attrs, func(a, b any) bool { return reflect.DeepEqual(a, b) }) {
		return e.view(id), false
	}
	now := s.clk.Now()
	if stateChanged && e.available {
		e.changed = now
	}
	e.value, e.reported, e.attrs, e.updated = value, true, maps.Clone(attrs), now
	return s.publish(id, e), true
}

// SetAvailable records whether an entity is reachable. It publishes and
// reports true only when availability changed.
func (s *Store) SetAvailable(id string, available bool) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.states[id]
	if !ok || e.available == available {
		if ok {
			return e.view(id), false
		}
		return State{}, false
	}
	now := s.clk.Now()
	e.available, e.changed, e.updated = available, now, now
	return s.publish(id, e), true
}

func (s *Store) publish(id string, e *entry) State {
	v := e.view(id)
	s.bus.Publish(Event{Type: EventStateChanged, EntityID: id, Data: v})
	return v
}

// Get returns one entity's state.
func (s *Store) Get(id string) (State, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.states[id]
	if !ok {
		return State{}, false
	}
	return e.view(id), true
}

// List returns the states of ids, or of every entity if ids is empty,
// ordered by entity ID. Unknown IDs are skipped.
func (s *Store) List(ids ...string) []State {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(ids)
}

func (s *Store) list(ids []string) []State {
	if len(ids) == 0 {
		ids = make([]string, 0, len(s.states))
		for id := range s.states {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	out := make([]State, 0, len(ids))
	for _, id := range slices.Compact(ids) {
		if e, ok := s.states[id]; ok {
			out = append(out, e.view(id))
		}
	}
	return out
}

// Publish sends an event that isn't a state change (entity_added,
// adapter_status, …) on the bus, ordered with the state changes.
func (s *Store) Publish(ev Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bus.Publish(ev)
}

// Subscribe returns the current states and a subscription that receives
// every event published after them, with no gap and no duplicate.
func (s *Store) Subscribe(size int, match func(Event) bool) ([]State, *Sub) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.list(nil), s.bus.Subscribe(size, match)
}

// Watch subscribes to events published from now on, without a snapshot.
func (s *Store) Watch(size int, match func(Event) bool) *Sub {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bus.Subscribe(size, match)
}

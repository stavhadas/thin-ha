package history

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

type fakeStore struct {
	mu      sync.Mutex
	states  []store.HistoryState
	events  []store.HistoryEvent
	latest  []store.HistoryState
	fail    error
	appends int
	purged  []time.Time
	purgeN  []int64 // results of the next PurgeHistory calls
}

func (s *fakeStore) AppendHistory(_ context.Context, st []store.HistoryState, ev []store.HistoryEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.appends++
	if s.fail != nil {
		return s.fail
	}
	s.states = append(s.states, st...)
	s.events = append(s.events, ev...)
	return nil
}

func (s *fakeStore) PurgeHistory(_ context.Context, before time.Time, _ int) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return 0, s.fail
	}
	s.purged = append(s.purged, before)
	if len(s.purgeN) == 0 {
		return 0, nil
	}
	n := s.purgeN[0]
	s.purgeN = s.purgeN[1:]
	return n, nil
}

func (s *fakeStore) LatestHistoryStates(context.Context, time.Duration) ([]store.HistoryState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.latest, s.fail
}

// rows returns the written states as "entity=value" and events as "kind:entity".
func (s *fakeStore) rows() (states, events []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.states {
		states = append(states, r.EntityID+"="+string(r.State))
	}
	for _, e := range s.events {
		events = append(events, e.Kind+":"+e.EntityID+e.DeviceID+string(e.Data))
	}
	return states, events
}

var entities = map[string]registry.Entity{
	"sensor.t":       {ID: "sensor.t", DeviceID: "0x01", Domain: "sensor", DeviceClass: "temperature"},
	"sensor.p":       {ID: "sensor.p", DeviceID: "0x01", Domain: "sensor", DeviceClass: "power"},
	"sensor.n":       {ID: "sensor.n", DeviceID: "0x01", Domain: "sensor"},
	"switch.s":       {ID: "switch.s", DeviceID: "0x02", Domain: "switch"},
	"light.l":        {ID: "light.l", DeviceID: "0x02", Domain: "light"},
	"event.b":        {ID: "event.b", DeviceID: "0x03", Domain: "event"},
	"sensor.removed": {ID: "sensor.removed"},
}

type rig struct {
	rec    *Recorder
	st     *fakeStore
	states *state.Store
	clk    *clock.Fake
	cancel context.CancelFunc
	done   chan error
}

func newRig(t *testing.T, days int) *rig {
	t.Helper()
	clk := clock.NewFake(epoch)
	r := &rig{st: &fakeStore{}, states: state.New(clk, state.NewBus()), clk: clk}
	for id := range entities {
		if id != "sensor.removed" {
			r.states.Ensure(id, true)
		}
	}
	lookup := func(id string) (registry.Entity, bool) {
		e, ok := entities[id]
		return e, ok && id != "sensor.removed"
	}
	r.rec = New(Options{Store: r.st, States: r.states, Entity: lookup, Clock: clk,
		RetentionDays: func(context.Context) (int, error) { return days, nil }})
	return r
}

func (r *rig) start(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan error, 1)
	go func() { r.done <- r.rec.Run(ctx) }()
	t.Cleanup(r.stop)
	// Run has subscribed once its first timers are pending (flush, keyframe
	// and purge).
	r.waitTimers(t, 3)
}

func (r *rig) stop() {
	if r.cancel != nil {
		r.cancel()
		if err := <-r.done; err != nil {
			panic(err)
		}
		r.cancel = nil
	}
}

func (r *rig) waitTimers(t *testing.T, n int) {
	t.Helper()
	waitFor(t, "pending timers", func() bool { return r.clk.Pending() >= n })
}

// settle waits until the recorder has taken every queued event.
func (r *rig) settle(t *testing.T, pending int) {
	t.Helper()
	waitFor(t, "pending rows", func() bool {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		return len(r.rec.states)+len(r.rec.events) == pending
	})
}

// flush moves the clock to the next flush and waits for the write.
func (r *rig) flush(t *testing.T, appends int) {
	t.Helper()
	r.clk.Advance(FlushEvery)
	waitFor(t, "a write", func() bool { return r.st.appendCount() >= appends })
}

func (s *fakeStore) appendCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appends
}

// waitFor polls cond in real time while the recorder's goroutine works.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second) //nolint:forbidigo // real-time wait for the recorder goroutine
	for !cond() {
		if time.Now().After(deadline) { //nolint:forbidigo // as above
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(time.Millisecond) //nolint:forbidigo // as above
	}
}

func TestDeadbandsAndLogbook(t *testing.T) {
	r := newRig(t, 7)
	r.start(t)
	apply := func(id string, v any, attrs map[string]any) { r.states.Apply(id, v, attrs) }

	apply("sensor.t", 20.0, nil)                                                   // first value: stored
	apply("sensor.t", 20.1, nil)                                                   // inside 0.2 °C: not stored
	apply("sensor.t", 20.2, map[string]any{"unit": "°C"})                          // 0.2 from 20.0: stored
	apply("sensor.p", 100.0, nil)                                                  // stored
	apply("sensor.p", 100.5, nil)                                                  // under 1 %: not stored
	apply("sensor.p", 101.0, nil)                                                  // 1 %: stored
	apply("sensor.n", 1.0, nil)                                                    // no class: every change
	apply("sensor.n", 1.5, nil)                                                    //
	apply("switch.s", "on", nil)                                                   // stored, no logbook (first)
	apply("switch.s", "off", nil)                                                  // stored + logbook
	apply("light.l", "on", map[string]any{"brightness": 10.0, "color_mode": "xy"}) // stored
	apply("light.l", "on", map[string]any{"brightness": 20.0, "color_mode": "xy"}) // attribute: stored, no logbook
	apply("light.l", "on", map[string]any{"brightness": 20.0, "color_mode": "hs"}) // string attribute only: not stored
	apply("event.b", "2026-06-01T12:00:00Z", map[string]any{"event_type": "1_single"})
	apply("event.b", "2026-06-01T12:00:00Z", map[string]any{"event_type": "1_single", "x": 1.0}) // same press
	r.states.Publish(state.Event{Type: "device_joined", Data: map[string]any{"device_id": "0x09", "at": epoch}})
	r.states.Publish(state.Event{Type: "permit_join", Data: map[string]any{}}) // not logged
	r.settle(t, 13)
	r.flush(t, 1)

	states, events := r.st.rows()
	want := []string{"sensor.t=20", "sensor.t=20.2", "sensor.p=100", "sensor.p=101", "sensor.n=1", "sensor.n=1.5",
		"switch.s=\"on\"", "switch.s=\"off\"", "light.l=\"on\"", "light.l=\"on\""}
	if !slices.Equal(states, want) {
		t.Fatalf("states = %q\nwant %q", states, want)
	}
	wantEv := []string{`state_changed:switch.s0x02{"state":"off"}`, `event:event.b0x03{"event_type":"1_single"}`, `device_joined:0x09{}`}
	if !slices.Equal(events, wantEv) {
		t.Fatalf("events = %q\nwant %q", events, wantEv)
	}
	if r.st.states[8].Attrs == nil || string(r.st.states[8].Attrs) != `{"brightness":10}` || r.st.states[2].Attrs != nil {
		t.Fatalf("attrs = %s, %s", r.st.states[8].Attrs, r.st.states[2].Attrs)
	}

	// The 15-minute refresh stores a value inside the deadband.
	r.clk.Advance(Refresh)
	apply("sensor.t", 20.25, nil)
	r.settle(t, 1)
}

func TestAvailabilityAndRemoval(t *testing.T) {
	r := newRig(t, 7)
	r.start(t)
	r.states.Apply("sensor.t", 20.0, nil)
	r.states.Apply("event.b", "2026-06-01T12:00:00Z", nil)
	r.states.SetAvailable("sensor.t", false)
	r.states.SetAvailable("event.b", false)
	r.states.SetAvailable("sensor.t", true) // back with the same value: stored again
	r.states.SetAvailable("event.b", true)  // the last press isn't logged again
	r.states.Publish(state.Event{Type: "entity_removed", EntityID: "sensor.t"})
	r.states.Apply("sensor.removed", 1.0, nil) // not in the registry: ignored
	r.settle(t, 9)
	r.stop() // stopping writes what is pending

	states, events := r.st.rows()
	want := []string{"sensor.t=20", `sensor.t="unavailable"`, `event.b="unavailable"`, "sensor.t=20"}
	if !slices.Equal(states, want) {
		t.Fatalf("states = %q", states)
	}
	wantEv := []string{`event:event.b0x03{}`, `availability:sensor.t0x01{"available":false}`, `availability:event.b0x03{"available":false}`,
		`availability:sensor.t0x01{"available":true}`, `availability:event.b0x03{"available":true}`}
	if !slices.Equal(events, wantEv) {
		t.Fatalf("events = %q", events)
	}
	r.rec.mu.Lock()
	_, kept := r.rec.last["sensor.t"]
	r.rec.mu.Unlock()
	if kept {
		t.Fatal("removed entity still tracked")
	}
}

func TestFlushAtBatchSizeAndRetry(t *testing.T) {
	r := newRig(t, 7)
	r.st.fail = errors.New("disk full")
	r.start(t)
	for i := range FlushRows {
		r.states.Apply("sensor.n", float64(i), nil)
	}
	// The batch is written at once; it fails and is kept.
	waitFor(t, "a write at batch size", func() bool { return r.st.appendCount() == 1 })
	r.settle(t, FlushRows)
	r.st.mu.Lock()
	r.st.fail = nil
	r.st.mu.Unlock()
	r.flush(t, 2)
	if states, _ := r.st.rows(); len(states) != FlushRows {
		t.Fatalf("written = %d", len(states))
	}
	if r.rec.Flushed() != FlushRows {
		t.Fatalf("flushed = %d", r.rec.Flushed())
	}
}

func TestDropWhenTooMuchPending(t *testing.T) {
	r := newRig(t, 7)
	r.st.fail = errors.New("disk full")
	r.rec.mu.Lock()
	for range maxPending {
		r.rec.states = append(r.rec.states, store.HistoryState{EntityID: "sensor.n", State: json.RawMessage(`1`)})
	}
	r.rec.mu.Unlock()
	r.rec.flush(context.Background())
	r.rec.mu.Lock()
	r.rec.states = append(r.rec.states, store.HistoryState{EntityID: "sensor.n", State: json.RawMessage(`1`)})
	r.rec.mu.Unlock()
	r.rec.flush(context.Background()) // over the limit: dropped
	r.settle(t, 0)
}

func TestRestore(t *testing.T) {
	r := newRig(t, 7)
	r.st.latest = []store.HistoryState{
		{EntityID: "sensor.t", At: epoch.Add(-time.Minute), State: json.RawMessage(`21.5`)},
		{EntityID: "light.l", At: epoch.Add(-time.Hour), State: json.RawMessage(`"on"`), Attrs: json.RawMessage(`{"brightness":80}`)},
		{EntityID: "switch.s", At: epoch, State: json.RawMessage(`"unavailable"`)},
		{EntityID: "sensor.gone", At: epoch, State: json.RawMessage(`1`)},
		{EntityID: "sensor.n", At: epoch, State: json.RawMessage(`{`)},
	}
	if err := r.rec.Restore(context.Background()); err != nil {
		t.Fatal(err)
	}
	if st, _ := r.states.Get("sensor.t"); st.State != 21.5 {
		t.Fatalf("sensor.t = %+v", st)
	}
	if st, _ := r.states.Get("light.l"); st.State != "on" || st.Attributes["brightness"] != 80.0 {
		t.Fatalf("light.l = %+v", st)
	}
	if st, _ := r.states.Get("switch.s"); st.State != state.Unknown {
		t.Fatalf("switch.s = %+v", st)
	}
	// The restored value counts as stored: an equal report writes nothing.
	r.start(t)
	r.states.Apply("sensor.t", 21.5, map[string]any{"x": "y"})
	r.states.Apply("sensor.t", 21.6, nil)
	r.states.Apply("switch.s", "on", nil) // a marker: the bus keeps the order
	r.settle(t, 1)
	r.rec.mu.Lock()
	if r.rec.states[0].EntityID != "switch.s" {
		t.Errorf("pending = %+v", r.rec.states)
	}
	r.rec.mu.Unlock()

	r.st.fail = errors.New("db down")
	if err := r.rec.Restore(context.Background()); err == nil {
		t.Fatal("error hidden")
	}
}

func TestPurge(t *testing.T) {
	r := newRig(t, 2)
	r.st.purgeN = []int64{purgeBatch, 5} // two batches at start
	r.start(t)
	r.clk.Advance(PurgeEvery)
	waitFor(t, "3 purges", func() bool {
		r.st.mu.Lock()
		defer r.st.mu.Unlock()
		return len(r.st.purged) == 3
	})
	r.st.mu.Lock()
	defer r.st.mu.Unlock()
	if !r.st.purged[0].Equal(epoch.Add(-48*time.Hour)) || !r.st.purged[2].Equal(epoch.Add(PurgeEvery-48*time.Hour)) {
		t.Fatalf("purged = %v", r.st.purged)
	}
}

func TestPurgeErrors(t *testing.T) {
	r := newRig(t, 7)
	r.st.fail = errors.New("db down")
	r.rec.purge(context.Background()) // logged, no panic
	r.rec.opts.RetentionDays = func(context.Context) (int, error) { return 0, errors.New("no settings") }
	r.rec.purge(context.Background())
	if len(r.st.purged) != 0 {
		t.Fatal("purged")
	}
}

func TestOverflowResubscribes(t *testing.T) {
	r := newRig(t, 7)
	r.start(t)
	r.states.Apply("switch.s", "on", nil)
	r.settle(t, 1)
	// Hold the recorder's lock so that its queue fills and overflows.
	r.rec.mu.Lock()
	for i := range queueSize + 10 {
		r.states.Apply("sensor.n", float64(i), nil)
	}
	r.rec.mu.Unlock()
	// After resubscribing, the snapshot brings the latest value.
	waitFor(t, "the snapshot", func() bool {
		r.rec.mu.Lock()
		defer r.rec.mu.Unlock()
		l := r.rec.last["sensor.n"]
		return l != nil && l.value == float64(queueSize+9)
	})
}

func TestCommandsAndInterviews(t *testing.T) {
	r := newRig(t, 7)
	r.start(t)
	src := map[string]any{"kind": "automation", "id": "Night"}
	r.states.Publish(state.Event{Type: "command", EntityID: "switch.s", Data: map[string]any{"command": "toggle", "source": src}})
	r.states.Publish(state.Event{Type: "command", EntityID: "switch.gone", Data: map[string]any{"command": "toggle"}}) // unknown: skipped
	r.states.Publish(state.Event{Type: "device_interviewed", Data: map[string]any{"device_id": "0x09", "result": "started"}})
	r.states.Publish(state.Event{Type: "device_interviewed", Data: map[string]any{"device_id": "0x09", "result": "successful", "supported": true}})
	r.settle(t, 2)
	r.flush(t, 1)
	_, events := r.st.rows()
	want := []string{`command:switch.s0x02{"command":"toggle","source":{"id":"Night","kind":"automation"}}`,
		`device_interviewed:0x09{"result":"successful","supported":true}`}
	if !slices.Equal(events, want) {
		t.Fatalf("events = %q", events)
	}
}

func TestKeyframe(t *testing.T) {
	r := newRig(t, 7)
	r.start(t)
	r.states.Apply("sensor.t", 20.0, nil)
	r.states.Apply("light.l", "on", map[string]any{"brightness": 5.0})
	r.states.Apply("event.b", "2026-06-01T12:00:00Z", nil)
	r.states.SetAvailable("switch.s", false)
	r.settle(t, 5) // 2 states, a press, an unavailable row and its logbook entry
	r.clk.Advance(FlushEvery)
	waitFor(t, "a write", func() bool { return r.st.appendCount() == 1 })

	// Every entity but the button, with its current state; sensor.n and
	// sensor.p never reported. A flush at or after the keyframe writes it.
	r.clk.Advance(Keyframe - FlushEvery)
	r.clk.Advance(FlushEvery)
	waitFor(t, "the keyframe", func() bool {
		r.rec.Flush(context.Background()) // the keyframe and a flush can fire in either order
		r.st.mu.Lock()
		defer r.st.mu.Unlock()
		return len(r.st.states) == 6
	})
	states, _ := r.st.rows()
	got := slices.Clone(states[3:])
	slices.Sort(got)
	if want := []string{`light.l="on"`, "sensor.t=20", `switch.s="unavailable"`}; !slices.Equal(got, want) {
		t.Fatalf("keyframe = %q", got)
	}
}

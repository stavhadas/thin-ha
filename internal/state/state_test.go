package state

import (
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

var epoch = time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)

func newStore() (*Store, *clock.Fake, *Bus) {
	clk := clock.NewFake(epoch)
	bus := NewBus()
	return New(clk, bus), clk, bus
}

func next(t *testing.T, s *Sub) Event {
	t.Helper()
	select {
	case ev, ok := <-s.C():
		if !ok {
			t.Fatal("subscription closed")
		}
		return ev
	default:
		t.Fatal("no event")
	}
	return Event{}
}

func none(t *testing.T, s *Sub) {
	t.Helper()
	select {
	case ev := <-s.C():
		t.Fatalf("unexpected event %+v", ev)
	default:
	}
}

func TestApplyPublishesOnlyChanges(t *testing.T) {
	st, clk, _ := newStore()
	st.Ensure("switch.a", true)
	snap, sub := st.Subscribe(10, nil)
	defer sub.Close()
	if len(snap) != 1 || snap[0].State != Unknown || snap[0].LastChanged != epoch {
		t.Fatalf("snapshot = %+v", snap)
	}

	clk.Advance(time.Second)
	if _, ok := st.Apply("switch.a", "on", nil); !ok {
		t.Fatal("first report not a change")
	}
	ev := next(t, sub)
	got := ev.Data.(State)
	if ev.Type != EventStateChanged || got.State != "on" || !got.LastChanged.Equal(epoch.Add(time.Second)) {
		t.Fatalf("event = %+v", ev)
	}

	// The same report again: nothing.
	if _, ok := st.Apply("switch.a", "on", map[string]any{}); ok {
		t.Fatal("repeat report counted as change")
	}
	none(t, sub)

	// Only an attribute changes: last_updated moves, last_changed doesn't.
	clk.Advance(time.Second)
	s, ok := st.Apply("switch.a", "on", map[string]any{"brightness_pct": 50.0})
	if !ok || !s.LastChanged.Equal(epoch.Add(time.Second)) || !s.LastUpdated.Equal(epoch.Add(2*time.Second)) {
		t.Fatalf("state = %+v", s)
	}
	next(t, sub)

	if _, ok := st.Apply("switch.nope", "on", nil); ok {
		t.Fatal("unknown entity applied")
	}
}

func TestAvailability(t *testing.T) {
	st, clk, _ := newStore()
	st.Ensure("switch.a", true)
	st.Apply("switch.a", "on", nil)
	clk.Advance(time.Second)

	s, ok := st.SetAvailable("switch.a", false)
	if !ok || s.State != Unavailable || s.Available {
		t.Fatalf("state = %+v", s)
	}
	if _, ok := st.SetAvailable("switch.a", false); ok {
		t.Fatal("repeat availability counted")
	}
	// A report while offline is kept and shown once it is back.
	st.Apply("switch.a", "off", nil)
	if g, _ := st.Get("switch.a"); g.State != Unavailable {
		t.Fatalf("offline state = %v", g.State)
	}
	s, _ = st.SetAvailable("switch.a", true)
	if s.State != "off" {
		t.Fatalf("back online = %v", s.State)
	}
	if _, ok := st.SetAvailable("switch.nope", true); ok {
		t.Fatal("unknown entity")
	}
	if _, ok := st.Get("switch.nope"); ok {
		t.Fatal("unknown entity")
	}
}

func TestListAndRemove(t *testing.T) {
	st, _, _ := newStore()
	st.Ensure("b", true)
	st.Ensure("a", false)
	st.Ensure("a", true) // no effect
	if l := st.List(); len(l) != 2 || l[0].EntityID != "a" || l[0].Available {
		t.Fatalf("list = %+v", l)
	}
	if l := st.List("b", "x", "b"); len(l) != 1 || l[0].EntityID != "b" {
		t.Fatalf("list = %+v", l)
	}
	st.Remove("a")
	if l := st.List(); len(l) != 1 {
		t.Fatalf("after remove = %+v", l)
	}
}

func TestBusFilterOverflowAndClose(t *testing.T) {
	st, _, bus := newStore()
	only := bus.Subscribe(0, func(ev Event) bool { return ev.Type == "x" })
	all := bus.Subscribe(2, nil)

	st.Publish(Event{Type: "y"})
	st.Publish(Event{Type: "x"})
	if ev := next(t, only); ev.Type != "x" {
		t.Fatalf("filtered = %+v", ev)
	}
	// all has two queued; the third overflows it.
	st.Publish(Event{Type: "z"})
	if !all.Overflowed() || bus.Len() != 1 {
		t.Fatalf("overflow = %v, subs = %d", all.Overflowed(), bus.Len())
	}
	n := 0
	for range all.C() {
		n++
	}
	if n != 2 {
		t.Fatalf("drained %d", n)
	}
	all.Close() // already dropped: no panic
	only.Close()
	only.Close()
	if bus.Len() != 0 {
		t.Fatalf("subs = %d", bus.Len())
	}
}

func TestConcurrentApply(t *testing.T) {
	st, _, _ := newStore()
	st.Ensure("a", true)
	_, sub := st.Subscribe(10000, nil)
	defer sub.Close()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range 100 {
				st.Apply("a", float64(i*1000+j), nil)
				st.List()
			}
		}()
	}
	wg.Wait()
	if len(sub.C()) != 800 {
		t.Fatalf("events = %d", len(sub.C()))
	}
}

func BenchmarkApply(b *testing.B) {
	st, _, _ := newStore()
	st.Ensure("light.a", true)
	_, sub := st.Subscribe(1, func(Event) bool { return false })
	defer sub.Close()
	attrs := map[string]any{"brightness_pct": 50.0, "color_temp_kelvin": 3000.0}
	b.ReportAllocs()
	for i := range b.N {
		st.Apply("light.a", float64(i%2), attrs)
	}
}

func BenchmarkPublish10Subs(b *testing.B) {
	bus := NewBus()
	subs := make([]*Sub, 10)
	for i := range subs {
		subs[i] = bus.Subscribe(1, func(Event) bool { return false })
	}
	b.ReportAllocs()
	for range b.N {
		bus.Publish(Event{Type: EventStateChanged})
	}
	for _, s := range subs {
		s.Close()
	}
}

func TestEnsureWithFixedAttributes(t *testing.T) {
	st, _, _ := newStore()
	types := map[string]any{"event_types": []any{"1_single"}}
	st.EnsureWith("event.b", true, types)
	types["event_types"] = nil // the store keeps its own copy
	s, _ := st.Get("event.b")
	if s.State != Unknown || len(s.Attributes["event_types"].([]any)) != 1 {
		t.Fatalf("state = %+v", s)
	}
	st.Apply("event.b", "2027-01-01T00:00:00.000Z", map[string]any{"event_type": "1_single"})
	if s, _ := st.Get("event.b"); s.Attributes["event_types"] != nil {
		t.Fatalf("a report replaces the attributes: %+v", s)
	}
}

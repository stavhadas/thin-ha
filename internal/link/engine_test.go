package link

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	swA     = "switch.0xa4c1380000000001_switch"
	swB     = "switch.0xa4c1380000000002_switch"
	bulb1   = "light.0x0015800000000001_light"
	bulb2   = "light.0x0015800000000002_light"
	onoff   = "light.0x0015800000000003_light" // a light without brightness
	button  = "event.0x70c59cfffe3e5311_action"
	button2 = "event.0x70c59cfffe3e5312_action"
	syncEv  = "test_sync"
)

type call struct {
	entity, command string
	params          map[string]any
}

// fakeService is the state store, the links and a command recorder. With
// echo set, a command changes the entity's state as a device would.
type fakeService struct {
	*state.Store
	echo bool

	mu     sync.Mutex
	links  []service.Link
	calls  []call
	paused []string
	subs   chan struct{}
}

func (f *fakeService) SubscribeAll(size int) *state.Sub {
	sub := f.Watch(size, nil)
	f.subs <- struct{}{}
	return sub
}

func (f *fakeService) States(ids []string) []state.State { return f.List(ids...) }

func (f *fakeService) Entity(id string) (service.Entity, bool) {
	caps := map[string]string{
		bulb1: `{"supported_color_modes":["brightness","color_temp"]}`,
		bulb2: `{"supported_color_modes":["brightness"]}`,
		onoff: `{"supported_color_modes":["onoff"]}`,
	}[id]
	if caps == "" {
		caps = `{}`
	}
	domain, _, _ := strings.Cut(id, ".")
	return service.Entity{Entity: registry.Entity{ID: id, Domain: domain, Capabilities: json.RawMessage(caps)}}, true
}

func (f *fakeService) Links() []service.Link {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]service.Link(nil), f.links...)
}

func (f *fakeService) PauseLink(id string) {
	f.mu.Lock()
	for i := range f.links {
		if f.links[i].ID == id {
			f.links[i].Paused = true
		}
	}
	f.paused = append(f.paused, id)
	f.mu.Unlock()
	f.Publish(state.Event{Type: service.EventLinkUpdated})
}

func (f *fakeService) Command(ctx context.Context, entity, command string, params map[string]any) (service.Accepted, error) {
	if src := service.SourceOf(ctx); src.Kind != SourceKind || src.ID == "" {
		panic(fmt.Sprintf("source = %+v", src))
	}
	f.mu.Lock()
	f.calls = append(f.calls, call{entity, command, params})
	f.mu.Unlock()
	if f.echo {
		st, _ := f.Get(entity)
		attrs := map[string]any{}
		for k, v := range st.Attributes {
			attrs[k] = v
		}
		if b, ok := params["brightness_pct"]; ok {
			attrs["brightness_pct"] = float64(b.(int))
		}
		f.Apply(entity, map[string]string{"turn_on": "on", "turn_off": "off"}[command], attrs)
	}
	return service.Accepted{}, nil
}

func (f *fakeService) take() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.calls
	f.calls = nil
	return c
}

type rig struct {
	t      *testing.T
	clk    *clock.Fake
	svc    *fakeService
	synced chan struct{}
}

func start(t *testing.T, echo bool, links ...service.Link) *rig {
	t.Helper()
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	svc := &fakeService{Store: state.New(clk, state.NewBus()), echo: echo, links: links, subs: make(chan struct{}, 10)}
	for _, id := range []string{swA, swB, bulb1, bulb2, onoff, button, button2} {
		svc.Ensure(id, true)
	}
	for _, id := range []string{swA, swB, bulb1, bulb2, onoff} {
		svc.Apply(id, "off", nil)
	}
	r := &rig{t: t, clk: clk, svc: svc, synced: make(chan struct{}, 10)}
	eng := New(Options{Service: svc, Clock: clk, OnEvent: func(ev state.Event) {
		if ev.Type == syncEv {
			r.synced <- struct{}{}
		}
	}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	<-svc.subs
	r.drain() // Run has read the states and links
	return r
}

// drain waits until the engine has handled everything published so far,
// including the echoes of its own commands, and returns the commands sent.
func (r *rig) drain() []call {
	r.t.Helper()
	var all []call
	for {
		r.svc.Publish(state.Event{Type: syncEv})
		select {
		case <-r.synced:
		case <-time.After(2 * time.Second): //nolint:forbidigo // real-time wait for the engine goroutine
			r.t.Fatal("engine stuck")
		}
		c := r.svc.take()
		if len(c) == 0 {
			return all
		}
		all = append(all, c...)
	}
}

func (r *rig) expect(want ...string) {
	r.t.Helper()
	got := r.drain()
	var s []string
	for _, c := range got {
		x := c.entity + " " + c.command
		if b, ok := c.params["brightness_pct"]; ok {
			x += fmt.Sprintf(" %v", b)
		}
		s = append(s, x)
	}
	if fmt.Sprint(s) != fmt.Sprint(want) {
		r.t.Fatalf("commands = %q, want %q", s, want)
	}
}

func link(id string, entities []string, buttons ...service.LinkButton) service.Link {
	return service.Link{ID: id, Doc: service.LinkDoc{Version: 1, Name: id, Entities: entities, Buttons: buttons}}
}

func bri(n int) map[string]any { return map[string]any{"brightness_pct": float64(n)} }

func TestSwitchesBothWays(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{swA, swB}))
	r.svc.Apply(swA, "on", nil)
	r.expect(swB + " turn_on")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(swB, "off", nil)
	r.expect(swA + " turn_off")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(swA, "off", map[string]any{"linkquality": 40}) // attribute only
	r.expect()
}

func TestSwitchToBulbKeepsBulbBrightness(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{swA, bulb1}))
	r.svc.Apply(bulb1, "off", bri(30))
	r.expect()
	r.svc.Apply(swA, "on", nil)
	r.expect(bulb1 + " turn_on") // no brightness: the bulb keeps 30
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(bulb1, "on", bri(70))
	r.expect() // the switch has no brightness
}

func TestBulbBrightness(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{bulb1, bulb2, onoff}))
	r.svc.Apply(bulb1, "on", bri(40))
	r.expect(bulb2+" turn_on 40", onoff+" turn_on")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(bulb2, "on", bri(80))
	r.expect(bulb1 + " turn_on 80")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(onoff, "off", nil)
	r.expect(bulb1+" turn_off", bulb2+" turn_off")
}

func TestSettlingWindow(t *testing.T) {
	r := start(t, false, link("lnk_1", []string{bulb1, bulb2}))
	r.svc.Apply(bulb1, "on", bri(90))
	r.expect(bulb2 + " turn_on 90")
	r.svc.Apply(bulb2, "on", bri(35)) // a transition step, within 2 s
	r.expect()
	r.clk.Advance(1500 * time.Millisecond)
	r.svc.Apply(bulb2, "on", bri(90))
	r.expect()
	r.clk.Advance(time.Second)
	r.svc.Apply(bulb2, "on", bri(50)) // after the window: a real change
	r.expect(bulb1 + " turn_on 50")
}

func TestUnavailableMemberSkippedAndIgnored(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{swA, swB, bulb1}))
	r.svc.SetAvailable(swB, false)
	r.expect()
	r.svc.Apply(swA, "on", nil)
	r.expect(bulb1 + " turn_on")
	r.clk.Advance(3 * time.Second)
	r.svc.SetAvailable(swB, true) // from unavailable: never drives the link
	r.expect()
}

func TestLoopProtectionPauses(t *testing.T) {
	r := start(t, false, link("lnk_1", []string{swA, swB}))
	want := "on"
	for i := range LoopRuns {
		r.svc.Apply(swA, want, nil)
		if got := r.drain(); len(got) != 1 {
			t.Fatalf("run %d: %+v", i, got)
		}
		r.svc.Apply(swB, want, nil) // the echo, arriving within the window
		r.clk.Advance(100 * time.Millisecond)
		want = map[string]string{"on": "off", "off": "on"}[want]
	}
	r.expect() // echoes were inside the settling window
	r.clk.Advance(2 * time.Second)
	r.svc.Apply(swA, want, nil)
	r.expect() // the 21st propagation in 10 s
	r.svc.mu.Lock()
	paused := r.svc.paused
	r.svc.mu.Unlock()
	if fmt.Sprint(paused) != "[lnk_1]" {
		t.Fatalf("paused = %v", paused)
	}
	r.clk.Advance(time.Minute)
	r.svc.Apply(swA, "off", nil)
	r.expect() // still paused
}

func pressButton(r *rig, entity, typ string) {
	r.clk.Advance(time.Second)
	r.svc.Apply(entity, r.clk.Now().Format(time.RFC3339Nano), map[string]any{"event_type": typ})
}

func TestButtonTogglesOneDevice(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{swA}, service.LinkButton{Entity: button, EventType: "1_single"}))
	pressButton(r, button, "1_single")
	r.expect(swA + " turn_on")
	pressButton(r, button, "1_single")
	r.expect(swA + " turn_off")
	r.svc.SetAvailable(button, false)
	r.svc.SetAvailable(button, true) // availability is not a press
	r.expect()
	pressButton(r, button, "2_single") // another press type
	r.expect()
	pressButton(r, button2, "1_single") // another button
	r.expect()
}

func TestButtonTogglesGroup(t *testing.T) {
	r := start(t, true, link("lnk_1", []string{swA, bulb1}, service.LinkButton{Entity: button, EventType: "1_double"}))
	r.svc.Apply(bulb1, "on", bri(20))
	r.expect(swA + " turn_on")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(swA, "off", nil)
	r.expect(bulb1 + " turn_off")
	r.clk.Advance(3 * time.Second)
	r.svc.Apply(bulb1, "on", nil) // bulb on, switch off: one member on
	r.expect(swA + " turn_on")
	r.svc.Apply(swA, "off", nil) // within settling: ignored, the link is out of step
	r.expect()
	pressButton(r, button, "1_double")
	r.expect(bulb1 + " turn_off") // any on → all off
	pressButton(r, button, "1_double")
	r.expect(swA+" turn_on", bulb1+" turn_on") // all on, no brightness from a button
}

func TestLinkEditsReindex(t *testing.T) {
	r := start(t, true)
	r.svc.Apply(swA, "on", nil)
	r.expect()
	r.svc.mu.Lock()
	r.svc.links = []service.Link{link("lnk_1", []string{swA, swB})}
	r.svc.mu.Unlock()
	r.svc.Publish(state.Event{Type: service.EventLinkAdded})
	r.clk.Advance(time.Second)
	r.svc.Apply(swA, "off", nil)
	r.expect() // both already off
	r.svc.Apply(swA, "on", nil)
	r.expect(swB + " turn_on")
}

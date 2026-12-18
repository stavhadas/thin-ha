package automation

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/migrations"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	devA    = "0xa4c1380000000001"
	devB    = "0xa4c1380000000002"
	devBulb = "0xa4c1380000000003"
	devTemp = "0xa4c1380000000004"
	devBtn  = "0xa4c1380000000005"
	devDoor = "0xa4c1380000000006"
	swA     = "switch." + devA + "_switch"
	swB     = "switch." + devB + "_switch"
	bulb    = "light." + devBulb + "_light"
	temp    = "sensor." + devTemp + "_temperature"
	button  = "event." + devBtn + "_action"
	door    = "binary_sensor." + devDoor + "_contact"
)

// Monday 2027-04-05 06:00 UTC.
var epoch = time.Date(2027, 4, 5, 6, 0, 0, 0, time.UTC)

type fakeAdapter struct {
	mu      sync.Mutex
	status  adapter.Status
	devices []adapter.Device
	events  chan adapter.Event
	cmds    []adapter.Command
	failOn  string // device ID whose commands fail
}

func (f *fakeAdapter) Name() string                 { return "zigbee" }
func (f *fakeAdapter) Run(context.Context) error    { return nil }
func (f *fakeAdapter) Events() <-chan adapter.Event { return f.events }
func (f *fakeAdapter) Status() adapter.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}
func (f *fakeAdapter) Devices() []adapter.Device {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.devices)
}
func (f *fakeAdapter) PermitJoin(context.Context, int) error { return nil }
func (f *fakeAdapter) RemoveDevice(context.Context, string, bool) error {
	return nil
}
func (f *fakeAdapter) Command(_ context.Context, c adapter.Command) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, c)
	if c.DeviceID == f.failOn {
		return adapter.ErrUnknownDevice
	}
	return nil
}

func devices() []adapter.Device {
	dev := func(id, model string, caps ...adapter.Capability) adapter.Device {
		return adapter.Device{ID: id, Manufacturer: "Sim", Model: model, PowerSource: adapter.PowerMains,
			Interview: adapter.InterviewSuccessful, Supported: true, Capabilities: caps}
	}
	return []adapter.Device{
		dev(devA, "SW", adapter.Capability{Key: "switch", Domain: "switch"}),
		dev(devB, "SW", adapter.Capability{Key: "switch", Domain: "switch"}),
		dev(devBulb, "BULB", adapter.Capability{Key: "light", Domain: "light", Attributes: map[string]any{"supported_color_modes": []string{"brightness"}}}),
		dev(devTemp, "TEMP", adapter.Capability{Key: "temperature", Domain: "sensor", DeviceClass: "temperature"}),
		dev(devBtn, "BTN", adapter.Capability{Key: "action", Domain: "event", Attributes: map[string]any{"event_types": []string{"1_single", "1_double"}}}),
		dev(devDoor, "DOOR", adapter.Capability{Key: "contact", Domain: "binary_sensor", DeviceClass: "door"}),
	}
}

type rig struct {
	t       *testing.T
	ctx     context.Context
	clk     *clock.Fake
	ad      *fakeAdapter
	db      *store.DB
	svc     *service.Service
	eng     *Engine
	traces  chan Trace
	blocked chan string
	stopEng func()
	place   scheduler.Place
}

// start runs a service and an engine over a fresh database.
func start(t *testing.T) *rig {
	t.Helper()
	ctx := service.WithSystem(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rig{t: t, ctx: ctx, clk: clock.NewFake(epoch), db: db,
		ad:    &fakeAdapter{status: adapter.Status{State: adapter.StatusReady}, devices: devices(), events: make(chan adapter.Event, 64)},
		place: scheduler.Place{Loc: time.UTC, Lat: 52.52, Lon: 13.405, Has: true}}
	reg, err := registry.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	r.svc = service.New(service.Options{Registry: reg, States: state.New(r.clk, state.NewBus()), Adapter: r.ad, Clock: r.clk, DB: db})
	if err := r.svc.Load(ctx); err != nil {
		t.Fatal(err)
	}
	sctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { _ = r.svc.Run(sctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	r.waitFor(func() bool {
		for _, st := range r.svc.States(nil) {
			if !st.Available {
				return false
			}
		}
		return len(r.svc.States(nil)) == 6
	})
	r.startEngine()
	return r
}

// startEngine starts a new engine, as after a restart.
func (r *rig) startEngine() {
	r.traces, r.blocked = make(chan Trace, 100), make(chan string, 100)
	r.eng = New(Options{Service: r.svc, Timers: r.db, Clock: r.clk, Place: func() scheduler.Place { return r.place },
		OnTrace: func(tr Trace) { r.traces <- tr }})
	r.eng.waiting = func(id string) { r.blocked <- id }
	ctx, cancel := context.WithCancel(r.ctx)
	done := make(chan error, 1)
	go func() { done <- r.eng.Run(ctx) }()
	r.stopEng = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			r.t.Error(err)
		}
	})
	r.t.Cleanup(r.stopEng)
	select {
	case <-r.eng.ready:
	case <-time.After(3 * time.Second): //nolint:forbidigo // real-time wait for the engine goroutine
		r.t.Fatal("engine not ready")
	}
}

func (r *rig) waitFor(cond func() bool) {
	r.t.Helper()
	deadline := time.Now().Add(3 * time.Second) //nolint:forbidigo // real time: waits for other goroutines
	for !cond() {
		if time.Now().After(deadline) { //nolint:forbidigo // as above
			r.t.Fatal("condition not met")
		}
		time.Sleep(time.Millisecond) //nolint:forbidigo // as above
	}
}

// create saves an automation and returns its ID.
func (r *rig) create(doc string) string {
	r.t.Helper()
	a, err := r.svc.CreateAutomation(r.ctx, json.RawMessage(doc))
	if err != nil {
		r.t.Fatalf("create: %v", err)
	}
	r.waitFor(func() bool { return r.eng.Has(a.ID) })
	return a.ID
}

// report sends a device report and waits until the state store has it.
func (r *rig) report(device, key string, value any, attrs map[string]any) {
	r.t.Helper()
	r.clk.Advance(time.Millisecond) // a new last_updated, even while unavailable
	before := r.updated()
	r.ad.events <- adapter.Event{Kind: adapter.EventState, DeviceID: device, Values: []adapter.Value{{Key: key, State: value, Attributes: attrs}}}
	r.waitFor(func() bool { return r.updated() != before })
}

// updated is a fingerprint of every state, to see that a report landed.
func (r *rig) updated() string {
	b, _ := json.Marshal(r.svc.States(nil))
	return string(b)
}

func (r *rig) press(eventType string) {
	r.t.Helper()
	r.clk.Advance(time.Second) // a new press time
	r.report(devBtn, "action", r.clk.Now().UTC().Format(time.RFC3339Nano),
		map[string]any{"event_type": eventType, "event_types": []any{"1_single", "1_double"}})
}

var entityOf = map[string]string{devA: swA, devB: swB, devBulb: bulb, devTemp: temp, devBtn: button, devDoor: door}

func (r *rig) setAvailable(device string, available bool) {
	r.t.Helper()
	r.ad.events <- adapter.Event{Kind: adapter.EventAvailability, DeviceID: device, Available: available}
	r.waitFor(func() bool {
		st := r.svc.States([]string{entityOf[device]})
		return len(st) == 1 && st[0].Available == available
	})
}

// trace returns the next trace.
func (r *rig) trace() Trace {
	r.t.Helper()
	select {
	case tr := <-r.traces:
		return tr
	case <-time.After(3 * time.Second): //nolint:forbidigo // real-time wait for the engine goroutine
		r.t.Fatal("no trace")
	}
	return Trace{}
}

// noTrace checks that no run finished.
func (r *rig) noTrace() {
	r.t.Helper()
	select {
	case tr := <-r.traces:
		r.t.Fatalf("unexpected trace: %+v", tr)
	case <-time.After(50 * time.Millisecond): //nolint:forbidigo // real-time wait for the engine goroutine
	}
}

// waiting returns once a run is blocked in a delay or wait.
func (r *rig) waiting() {
	r.t.Helper()
	select {
	case <-r.blocked:
	case <-time.After(3 * time.Second): //nolint:forbidigo // real-time wait for the engine goroutine
		r.t.Fatal("no run is waiting")
	}
}

// commands returns the commands sent since the last call, as "device command".
func (r *rig) commands() []string {
	r.ad.mu.Lock()
	defer r.ad.mu.Unlock()
	var out []string
	for _, c := range r.ad.cmds {
		out = append(out, c.DeviceID+" "+c.Name)
	}
	r.ad.cmds = nil
	return out
}

func cmd(device, name string) string { return device + " " + name }

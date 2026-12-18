package service

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/migrations"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	sw    = "0xa4c1380000000003"
	bulb  = "0x00124b0000000001"
	door  = "0x00158d0000000001"
	swL   = "switch." + sw + "_switch_left"
	swR   = "switch." + sw + "_switch_right"
	light = "light." + bulb + "_light"
	cont  = "binary_sensor." + door + "_contact"
)

var epoch = time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)

type fakeAdapter struct {
	name    string // "" = zigbee
	mu      sync.Mutex
	status  adapter.Status
	devices []adapter.Device
	events  chan adapter.Event
	cmds    []adapter.Command
	permits []int
	err     error
	removed []string
}

func (f *fakeAdapter) Name() string {
	if f.name == "" {
		return "zigbee"
	}
	return f.name
}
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

func (f *fakeAdapter) PermitJoin(_ context.Context, secs int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.permits = append(f.permits, secs)
	return f.err
}

func (f *fakeAdapter) Command(_ context.Context, c adapter.Command) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cmds = append(f.cmds, c)
	return f.err
}

func (f *fakeAdapter) RemoveDevice(_ context.Context, id string, force bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, id+map[bool]string{true: "!", false: ""}[force])
	return f.err
}

func (f *fakeAdapter) set(fn func(*fakeAdapter)) {
	f.mu.Lock()
	fn(f)
	f.mu.Unlock()
}

func rigDevices() []adapter.Device {
	return []adapter.Device{
		{ID: sw, Manufacturer: "Tuya", Model: "TS0012", PowerSource: adapter.PowerBattery, Interview: adapter.InterviewSuccessful, Supported: true,
			Capabilities: []adapter.Capability{{Key: "switch_left", Domain: "switch", Label: "Left"}, {Key: "switch_right", Domain: "switch", Label: "Right"}}},
		{ID: bulb, Manufacturer: "Simulated", Model: "SIM-LIGHT-1", PowerSource: adapter.PowerMains, Interview: adapter.InterviewSuccessful, Supported: true,
			Capabilities: []adapter.Capability{{Key: "light", Domain: "light", Attributes: map[string]any{
				"supported_color_modes": []string{"color_temp"}, "min_color_temp_kelvin": 2203, "max_color_temp_kelvin": 6536}}}},
		{ID: door, Manufacturer: "Simulated", Model: "SIM-CONTACT-1", PowerSource: adapter.PowerBattery, Interview: adapter.InterviewSuccessful, Supported: true,
			Capabilities: []adapter.Capability{{Key: "contact", Domain: "binary_sensor", DeviceClass: "contact", Label: "Contact"}}},
	}
}

type rig struct {
	svc  *Service
	ad   *fakeAdapter
	clk  *clock.Fake
	bus  *state.Bus
	all  *state.Sub
	stop func()
}

// start runs a service over the rig's Zigbee fake and any extra adapters.
func start(t *testing.T, extra ...*fakeAdapter) *rig {
	t.Helper()
	ctx := WithSystem(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "s.db"), migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	reg, err := registry.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{ad: &fakeAdapter{status: adapter.Status{State: adapter.StatusReady}, devices: rigDevices(), events: make(chan adapter.Event, 64)},
		clk: clock.NewFake(epoch), bus: state.NewBus()}
	more := make([]adapter.Adapter, 0, len(extra))
	for _, a := range extra {
		more = append(more, a)
	}
	r.svc = New(Options{Registry: reg, States: state.New(r.clk, r.bus), Adapter: r.ad, Adapters: more, Clock: r.clk, DB: db})
	if err := r.svc.LoadLinks(ctx); err != nil {
		t.Fatal(err)
	}
	r.all = r.svc.SubscribeAll(1000)
	rctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- r.svc.Run(rctx) }()
	r.stop = sync.OnceFunc(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		r.all.Close()
	})
	t.Cleanup(r.stop)
	return r
}

// until returns the next bus event of typ.
func (r *rig) until(t *testing.T, typ string, cond func(state.Event) bool) state.Event {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case ev := <-r.all.C():
			if ev.Type == typ && (cond == nil || cond(ev)) {
				return ev
			}
		case <-timeout:
			t.Fatalf("no %s event", typ)
		}
	}
}

func (r *rig) send(ev adapter.Event) { r.ad.events <- ev }

func TestReconcileAndState(t *testing.T) {
	r := start(t)
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == swR }) // the last one

	ents := r.svc.Entities(EntityFilter{})
	if len(ents) != 4 {
		t.Fatalf("entities = %d", len(ents))
	}
	e, ok := r.svc.Entity(swL)
	if !ok || e.Name != "Tuya TS0012 Left" || e.State != state.Unknown || !e.Available {
		t.Fatalf("entity = %+v", e)
	}
	d, ok := r.svc.Device(sw)
	if !ok || d.Status != registry.StatusReady || !d.Available || len(d.EntityIDs) != 2 {
		t.Fatalf("device = %+v", d)
	}
	if len(r.svc.Devices("", "")) != 3 || len(r.svc.Devices(registry.StatusRemoved, "")) != 0 || len(r.svc.Areas()) != 0 {
		t.Fatal("device filters")
	}
	if got := r.svc.Entities(EntityFilter{Domain: "switch"}); len(got) != 2 {
		t.Fatalf("switches = %d", len(got))
	}
	fav := true
	if got := r.svc.Entities(EntityFilter{Favorite: &fav}); len(got) != 0 {
		t.Fatalf("favorites = %d", len(got))
	}

	// Reports, availability.
	r.send(adapter.Event{Kind: adapter.EventState, DeviceID: sw, Values: []adapter.Value{{Key: "switch_left", State: "on"}, {Key: "nope", State: "x"}}})
	ev := r.until(t, state.EventStateChanged, func(ev state.Event) bool { return ev.EntityID == swL && ev.Data.(state.State).State != state.Unknown })
	if ev.Data.(state.State).State != "on" {
		t.Fatalf("state = %+v", ev)
	}
	r.send(adapter.Event{Kind: adapter.EventAvailability, DeviceID: sw, Available: false})
	r.until(t, EventDeviceUpdated, nil)
	if st := r.svc.States([]string{swL, swR}); len(st) != 2 || st[0].Available || st[0].State != state.Unavailable {
		t.Fatalf("states = %+v", st)
	}
	if d, _ := r.svc.Device(sw); d.Available {
		t.Fatal("device still available")
	}

	// The adapter going down makes everything unavailable.
	r.ad.set(func(f *fakeAdapter) { f.status = adapter.Status{State: adapter.StatusDown, Reason: "bridge_offline"} })
	r.send(adapter.Event{Kind: adapter.EventStatus})
	if ev := r.until(t, EventAdapterStatus, nil); ev.Data.(map[string]any)["reason"] != "bridge_offline" {
		t.Fatalf("adapter status = %+v", ev)
	}
	if e, _ := r.svc.Entity(light); e.Available {
		t.Fatal("light available while adapter down")
	}
	if r.svc.Zigbee().State != adapter.StatusDown {
		t.Fatal("zigbee status")
	}

	// A device drops an entity and another leaves the list.
	r.ad.set(func(f *fakeAdapter) {
		f.status = adapter.Status{State: adapter.StatusReady}
		f.devices = rigDevices()[:2]
		f.devices[0].Capabilities = f.devices[0].Capabilities[:1]
	})
	r.send(adapter.Event{Kind: adapter.EventDevices})
	r.until(t, EventDeviceUpdated, func(ev state.Event) bool { return ev.Data.(Device).ID == door })
	if d, _ := r.svc.Device(door); d.Status != registry.StatusRemoved || d.Available {
		t.Fatalf("door = %+v", d)
	}
	if e, _ := r.svc.Entity(swR); e.Available || !e.Missing {
		t.Fatalf("right = %+v", e)
	}
}

func TestPairingEvents(t *testing.T) {
	r := start(t)
	r.send(adapter.Event{Kind: adapter.EventJoined, DeviceID: "0x1", At: epoch})
	if ev := r.until(t, EventDeviceJoined, nil); ev.Data.(map[string]any)["device_id"] != "0x1" {
		t.Fatalf("joined = %+v", ev)
	}
	r.send(adapter.Event{Kind: adapter.EventInterview, DeviceID: "0x1", Interview: adapter.InterviewPending})
	if ev := r.until(t, EventDeviceInterviewed, nil); ev.Data.(map[string]any)["result"] != "started" {
		t.Fatalf("interview = %+v", ev)
	}
	r.send(adapter.Event{Kind: adapter.EventInterview, DeviceID: "0x1", Interview: adapter.InterviewSuccessful, Supported: true})
	if ev := r.until(t, EventDeviceInterviewed, nil); ev.Data.(map[string]any)["supported"] != true {
		t.Fatalf("interview = %+v", ev)
	}
	r.send(adapter.Event{Kind: adapter.EventLeft, DeviceID: "0x1"})
	r.until(t, EventDeviceLeft, nil)

	// A new device: interviewing, then ready with entities.
	r.ad.set(func(f *fakeAdapter) {
		f.devices = append(f.devices, adapter.Device{ID: "0xa4c1380000000011", Interview: adapter.InterviewPending})
	})
	r.send(adapter.Event{Kind: adapter.EventDevices})
	if ev := r.until(t, EventDeviceAdded, nil); ev.Data.(Device).Status != registry.StatusInterviewing {
		t.Fatalf("added = %+v", ev)
	}
	r.ad.set(func(f *fakeAdapter) {
		f.devices[3] = adapter.Device{ID: "0xa4c1380000000011", Interview: adapter.InterviewSuccessful, Supported: true, Model: "TS0011",
			Capabilities: []adapter.Capability{{Key: "switch", Domain: "switch"}}}
	})
	r.send(adapter.Event{Kind: adapter.EventDevices})
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == "switch.0xa4c1380000000011_switch" })
	if d, _ := r.svc.Device("0xa4c1380000000011"); d.Status != registry.StatusReady {
		t.Fatalf("device = %+v", d)
	}
	for _, d := range []adapter.Device{{Interview: adapter.InterviewFailed}, {Interview: adapter.InterviewSuccessful}} {
		if got := deviceStatus(d); got != registry.StatusUnsupported {
			t.Fatalf("status(%+v) = %s", d, got)
		}
	}
}

func TestPermitJoin(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	until, err := r.svc.PermitJoin(ctx, 120)
	if err != nil || !until.Equal(epoch.Add(2*time.Minute)) {
		t.Fatalf("permit = %v, %v", until, err)
	}
	if _, err := r.svc.PermitJoin(ctx, 0); CodeOf(err) != CodeValidation {
		t.Fatalf("0 s = %v", err)
	}
	if _, err := r.svc.PermitJoin(WithPrincipal(ctx, Principal{Role: RoleUser}), 10); CodeOf(err) != CodeForbidden {
		t.Fatalf("user = %v", err)
	}
	if err := r.svc.StopPermitJoin(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.StopPermitJoin(WithPrincipal(ctx, Principal{Role: RoleUser})); CodeOf(err) != CodeForbidden {
		t.Fatal("user stopped pairing")
	}
	r.ad.set(func(f *fakeAdapter) { f.err = adapter.ErrTimeout })
	if _, err := r.svc.PermitJoin(ctx, 10); CodeOf(err) != CodeAdapterUnavailable {
		t.Fatalf("timeout = %v", err)
	}
	r.ad.set(func(f *fakeAdapter) { f.err = errors.New("busy") })
	if err := r.svc.StopPermitJoin(ctx); CodeOf(err) != CodeInternal {
		t.Fatalf("refused = %v", err)
	}

	// Status with pairing open: a permit_join event now and every 5 s.
	r.ad.set(func(f *fakeAdapter) {
		f.status = adapter.Status{State: adapter.StatusReady, PermitJoin: true, PermitJoinUntil: epoch.Add(12 * time.Second)}
	})
	r.send(adapter.Event{Kind: adapter.EventStatus})
	if ev := r.until(t, EventPermitJoin, nil); ev.Data.(map[string]any)["remaining"] != 12 {
		t.Fatalf("permit = %+v", ev)
	}
	for r.clk.Pending() == 0 {
		time.Sleep(time.Millisecond)
	}
	r.clk.Advance(5 * time.Second)
	if ev := r.until(t, EventPermitJoin, nil); ev.Data.(map[string]any)["remaining"] != 7 {
		t.Fatalf("tick = %+v", ev)
	}

	sub, ignored, err := r.svc.SubscribeEvents(ctx, 10, []string{"zigbee", "device", "weather"})
	if err != nil || !slices.Equal(ignored, []string{"weather"}) {
		t.Fatalf("subscribe = %v %v", ignored, err)
	}
	sub.Close()
	if _, _, err := r.svc.SubscribeEvents(WithPrincipal(ctx, Principal{Role: RoleUser}), 10, []string{"zigbee"}); CodeOf(err) != CodeForbidden {
		t.Fatalf("user zigbee = %v", err)
	}
}

func TestCommands(t *testing.T) {
	r := start(t)
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == swR }) // the last one
	ctx := WithSystem(context.Background())

	acc, err := r.svc.Command(ctx, light, "turn_on", map[string]any{"brightness_pct": 40.0, "color_temp_kelvin": 9000.0, "transition": 1.0})
	if err != nil || !slices.Equal(acc.Notes, []string{"color_temp_kelvin clamped to 6536"}) || !acc.At.Equal(epoch) {
		t.Fatalf("command = %+v, %v", acc, err)
	}
	r.ad.mu.Lock()
	c := r.ad.cmds[0]
	r.ad.mu.Unlock()
	if c.DeviceID != bulb || c.Key != "light" || c.Params["brightness_pct"] != 40 || c.Params["color_temp_kelvin"] != 6536 || c.Params["transition"] != 1.0 {
		t.Fatalf("sent = %+v", c)
	}
	if _, err := r.svc.Command(ctx, swL, "toggle", nil); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		id, cmd string
		params  map[string]any
		code    string
	}{
		{"switch.nope", "turn_on", nil, CodeEntityNotFound},
		{swL, "open", nil, CodeValidation},
		{swL, "turn_on", map[string]any{"x": 1.0}, CodeValidation},
		{cont, "turn_on", nil, CodeValidation},
		{light, "blink", nil, CodeValidation},
		{light, "turn_on", map[string]any{"brightness_pct": 101.0}, CodeValidation},
		{light, "turn_on", map[string]any{"brightness_pct": 1.5}, CodeValidation},
		{light, "turn_on", map[string]any{"transition": 301.0}, CodeValidation},
		{light, "turn_on", map[string]any{"color_temp_kelvin": 500.0}, CodeValidation},
		{light, "turn_on", map[string]any{"rgb": []any{1.0, 2.0, 3.0}, "color_temp_kelvin": 3000.0}, CodeValidation},
		{light, "turn_on", map[string]any{"rgb": []any{1.0, 2.0}}, CodeValidation},
		{light, "turn_on", map[string]any{"rgb": []any{1.0, 2.0, 300.0}}, CodeValidation},
		{light, "turn_on", map[string]any{"rgb": []any{1.0, 2.0, 3.0}}, CodeNotSupported},
		{light, "turn_off", map[string]any{"brightness_pct": 1.0}, CodeValidation},
		{light, "toggle", map[string]any{"transition": 1.0}, CodeValidation},
	}
	for _, c := range cases {
		if _, err := r.svc.Command(ctx, c.id, c.cmd, c.params); CodeOf(err) != c.code {
			t.Errorf("%s %s %v: %v, want %s", c.id, c.cmd, c.params, err, c.code)
		}
	}

	// Not dimmable / no colour temperature.
	if _, _, err := validate("light", "turn_on", map[string]any{"brightness_pct": 5}, map[string]any{"supported_color_modes": []any{"onoff"}}); CodeOf(err) != CodeNotSupported {
		t.Fatalf("onoff dim = %v", err)
	}
	if _, _, err := validate("light", "turn_on", map[string]any{"color_temp_kelvin": 3000}, map[string]any{"supported_color_modes": []any{"brightness"}}); CodeOf(err) != CodeNotSupported {
		t.Fatalf("no ct = %v", err)
	}

	// Adapter errors map to codes.
	for err, code := range map[error]string{
		adapter.ErrNotSupported:  CodeNotSupported,
		adapter.ErrUnknownDevice: CodeEntityUnavailable,
		adapter.ErrTimeout:       CodeAdapterUnavailable,
		errors.New("boom"):       CodeInternal,
	} {
		r.ad.set(func(f *fakeAdapter) { f.err = err })
		_, got := r.svc.Command(ctx, swL, "turn_on", nil)
		if CodeOf(got) != code || got.Error() == "" || !errors.Is(got, err) {
			t.Errorf("%v → %v, want %s", err, got, code)
		}
	}
	r.ad.set(func(f *fakeAdapter) { f.err = nil })

	// Unavailable entity, then adapter down.
	r.send(adapter.Event{Kind: adapter.EventAvailability, DeviceID: sw, Available: false})
	r.until(t, EventDeviceUpdated, nil)
	if _, err := r.svc.Command(ctx, swL, "turn_on", nil); CodeOf(err) != CodeEntityUnavailable {
		t.Fatalf("unavailable = %v", err)
	}
	r.ad.set(func(f *fakeAdapter) { f.status = adapter.Status{State: adapter.StatusDown} })
	if _, err := r.svc.Command(ctx, swL, "turn_on", nil); CodeOf(err) != CodeAdapterUnavailable {
		t.Fatalf("down = %v", err)
	}
	if CodeOf(errors.New("x")) != CodeInternal || (&Error{Code: "a", Detail: "b"}).Error() != "a: b" {
		t.Fatal("error helpers")
	}
}

func TestSubscribeStates(t *testing.T) {
	r := start(t)
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == swR }) // the last one
	snap, sub := r.svc.SubscribeStates(10, EntityFilter{}, nil, []string{"switch"})
	defer sub.Close()
	if len(snap) != 2 {
		t.Fatalf("snapshot = %d", len(snap))
	}
	r.send(adapter.Event{Kind: adapter.EventState, DeviceID: door, Values: []adapter.Value{{Key: "contact", State: "on"}}})
	r.send(adapter.Event{Kind: adapter.EventState, DeviceID: sw, Values: []adapter.Value{{Key: "switch_right", State: "on"}}})
	select {
	case ev := <-sub.C():
		if ev.EntityID != swR {
			t.Fatalf("event = %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event")
	}
	snap2, sub2 := r.svc.SubscribeStates(10, EntityFilter{IDs: []string{cont}}, []string{"area_x"}, nil)
	sub2.Close()
	if len(snap2) != 0 {
		t.Fatalf("area filter = %d", len(snap2))
	}
}

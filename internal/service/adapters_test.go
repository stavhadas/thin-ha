package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/state"
)

const (
	yee      = "0x00000000267f5344"
	yeeLight = "light." + yee + "_light"
)

func yeeAdapter() *fakeAdapter {
	return &fakeAdapter{name: "yeelight", status: adapter.Status{State: adapter.StatusReady}, events: make(chan adapter.Event, 64),
		devices: []adapter.Device{{ID: yee, Manufacturer: "Yeelight", Model: "ceilb", PowerSource: adapter.PowerMains,
			Interview: adapter.InterviewSuccessful, Supported: true,
			Capabilities: []adapter.Capability{{Key: "light", Domain: "light", Attributes: map[string]any{
				"supported_color_modes": []string{"color_temp"}, "min_color_temp_kelvin": 2700, "max_color_temp_kelvin": 6500}}}}}}
}

func TestTwoAdapters(t *testing.T) {
	y := yeeAdapter()
	r := start(t, y)
	ctx := WithSystem(context.Background())
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == yeeLight })
	if d, ok := r.svc.Device(yee); !ok || d.Adapter != "yeelight" || !d.Available {
		t.Fatalf("yeelight device = %+v", d)
	}

	// Each command goes to its device's adapter.
	if _, err := r.svc.Command(ctx, yeeLight, "turn_on", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Command(ctx, light, "turn_off", nil); err != nil {
		t.Fatal(err)
	}
	if len(y.cmds) != 1 || y.cmds[0].DeviceID != yee || len(r.ad.cmds) != 1 || r.ad.cmds[0].DeviceID != bulb {
		t.Fatalf("yeelight cmds %+v, zigbee cmds %+v", y.cmds, r.ad.cmds)
	}

	// Events of the second adapter reach the service.
	y.events <- adapter.Event{Kind: adapter.EventState, DeviceID: yee, Values: []adapter.Value{{Key: "light", State: "on"}}}
	r.until(t, state.EventStateChanged, func(ev state.Event) bool {
		return ev.EntityID == yeeLight && ev.Data.(state.State).State == "on"
	})

	// Zigbee going down leaves the Yeelight usable, and the error names the adapter.
	r.ad.set(func(f *fakeAdapter) { f.status = adapter.Status{State: adapter.StatusDown} })
	r.send(adapter.Event{Kind: adapter.EventStatus})
	r.until(t, EventAdapterStatus, func(ev state.Event) bool { return ev.Data.(map[string]any)["adapter"] == "zigbee" })
	if e, _ := r.svc.Entity(yeeLight); !e.Available {
		t.Fatal("yeelight unavailable while only zigbee is down")
	}
	if _, err := r.svc.Command(ctx, light, "turn_on", nil); CodeOf(err) != CodeAdapterUnavailable || detail(err) != "the Zigbee adapter is not ready" {
		t.Fatalf("zigbee down = %v", err)
	}
	y.set(func(f *fakeAdapter) { f.status = adapter.Status{State: adapter.StatusDown} })
	y.events <- adapter.Event{Kind: adapter.EventStatus}
	r.until(t, EventAdapterStatus, func(ev state.Event) bool { return ev.Data.(map[string]any)["adapter"] == "yeelight" })
	if _, err := r.svc.Command(ctx, yeeLight, "turn_on", nil); detail(err) != "the Yeelight adapter is not ready" {
		t.Fatalf("yeelight down = %v", err)
	}
	if st := r.svc.Adapters(); len(st) != 2 || st[0].Name != "zigbee" || st[1].Name != "yeelight" || st[1].State != adapter.StatusDown {
		t.Fatalf("adapters = %+v", st)
	}

	// Removing a device asks its own adapter.
	y.set(func(f *fakeAdapter) { f.status = adapter.Status{State: adapter.StatusReady} })
	if err := r.svc.RemoveDevice(ctx, yee, false); err != nil {
		t.Fatal(err)
	}
	if len(y.removed) != 1 || len(r.ad.removed) != 0 {
		t.Fatalf("removed: yeelight %v zigbee %v", y.removed, r.ad.removed)
	}
}

func TestPermitJoinFansOut(t *testing.T) {
	y := yeeAdapter()
	r := start(t, y)
	ctx := WithSystem(context.Background())

	// A failing Zigbee adapter doesn't block pairing on the other one.
	r.ad.set(func(f *fakeAdapter) { f.err = adapter.ErrUnavailable })
	if _, err := r.svc.PermitJoin(ctx, 60); err != nil {
		t.Fatal(err)
	}
	if len(y.permits) != 1 || y.permits[0] != 60 || len(r.ad.permits) != 1 {
		t.Fatalf("permits: yeelight %v zigbee %v", y.permits, r.ad.permits)
	}
	y.set(func(f *fakeAdapter) { f.err = errors.New("busy") })
	if err := r.svc.StopPermitJoin(ctx); CodeOf(err) != CodeAdapterUnavailable { // the first adapter's error
		t.Fatalf("both failing = %v", err)
	}

	// Pairing is open while any adapter has it open, until the latest closes.
	y.set(func(f *fakeAdapter) {
		f.status = adapter.Status{State: adapter.StatusReady, PermitJoin: true, PermitJoinUntil: epoch.Add(30 * time.Second)}
	})
	y.events <- adapter.Event{Kind: adapter.EventStatus}
	if ev := r.until(t, EventPermitJoin, nil); ev.Data.(map[string]any)["remaining"] != 30 {
		t.Fatalf("permit = %+v", ev)
	}
}

func TestDeviceOfUnwiredAdapter(t *testing.T) {
	// A Yeelight device saved by an earlier run whose adapter isn't wired
	// now is unavailable, and removing it only deletes it.
	y := yeeAdapter()
	r := start(t, y)
	r.until(t, EventEntityAdded, func(ev state.Event) bool { return ev.EntityID == yeeLight })
	r.stop()

	again := New(Options{Registry: r.svc.reg, States: r.svc.states, Adapter: r.ad, Clock: r.clk, DB: r.svc.db})
	if d, _ := again.Device(yee); d.Available {
		t.Fatal("device of an unwired adapter is available")
	}
	if _, err := again.Command(context.Background(), yeeLight, "turn_on", nil); CodeOf(err) != CodeAdapterUnavailable {
		t.Fatalf("command = %v", err)
	}
	if err := again.RemoveDevice(WithSystem(context.Background()), yee, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := again.Device(yee); ok {
		t.Fatal("not deleted")
	}
}

func detail(err error) string {
	var e *Error
	if errors.As(err, &e) {
		return e.Detail
	}
	return ""
}

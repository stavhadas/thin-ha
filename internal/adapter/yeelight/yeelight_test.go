package yeelight

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
	fake "github.com/stavhadas/thin-ha/sim/yeelight"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	ceilID  = "0x00000000267f5344"
	bulbID  = "0x00000000158ae1e4"
	ceilID2 = "0x00000000267f4fa9"
)

var epoch = time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)

type rig struct {
	a    *Adapter
	clk  *clock.Fake
	resp *fake.Responder
	devs map[string]*fake.Device
	stop func()
	held []adapter.Event
}

func start(t *testing.T, known []adapter.Device, devs ...*fake.Device) *rig {
	t.Helper()
	r := &rig{clk: clock.NewFake(epoch), devs: map[string]*fake.Device{}}
	for _, d := range devs {
		if err := d.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		r.devs[d.ID] = d
		t.Cleanup(d.Stop)
	}
	resp, err := fake.NewResponder(devs...)
	if err != nil {
		t.Fatal(err)
	}
	r.resp = resp
	t.Cleanup(resp.Close)
	r.a = New(Options{Clock: r.clk, Known: known, SearchAddrs: []string{resp.Addr()}, ListenAddr: "-"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.a.Run(ctx) }()
	r.stop = func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		for range r.a.Events() { // drained and closed
		}
	}
	t.Cleanup(func() {
		if r.stop != nil {
			r.stop()
		}
	})
	r.until(t, adapter.EventStatus, "", func(adapter.Event) bool { return r.a.Status().State == adapter.StatusReady })
	return r
}

// until returns the first event of kind for device ("" = any) matching
// cond. Events read while waiting that don't match are kept for later calls.
func (r *rig) until(t *testing.T, kind, device string, cond func(adapter.Event) bool) adapter.Event {
	t.Helper()
	match := func(ev adapter.Event) bool {
		return ev.Kind == kind && (device == "" || ev.DeviceID == device) && (cond == nil || cond(ev))
	}
	for i, ev := range r.held {
		if match(ev) {
			r.held = slices.Delete(r.held, i, i+1)
			return ev
		}
	}
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case ev := <-r.a.Events():
			if match(ev) {
				return ev
			}
			r.held = append(r.held, ev)
		case <-timeout.C:
			t.Fatalf("no %s event for %q", kind, device)
		}
	}
}

func (r *rig) state(t *testing.T, device, key string, cond func(adapter.Value) bool) adapter.Value {
	t.Helper()
	var out adapter.Value
	r.until(t, adapter.EventState, device, func(ev adapter.Event) bool {
		for _, v := range ev.Values {
			if v.Key == key && cond(v) {
				out = v
				return true
			}
		}
		return false
	})
	return out
}

func cmd(dev, key, name string, params map[string]any) adapter.Command {
	if params == nil {
		params = map[string]any{}
	}
	return adapter.Command{DeviceID: dev, Key: key, Name: name, Params: params}
}

func TestPairAndControl(t *testing.T) {
	ceil, bulb := fake.NewDevice(ceilID, "ceilb"), fake.NewDevice(bulbID, "color4")
	r := start(t, nil, ceil, bulb)
	ctx := context.Background()

	if len(r.a.Devices()) != 0 {
		t.Fatal("devices added before pairing")
	}
	if err := r.a.PermitJoin(ctx, 60); err != nil {
		t.Fatal(err)
	}
	if st := r.a.Status(); !st.PermitJoin || !st.PermitJoinUntil.Equal(epoch.Add(time.Minute)) {
		t.Fatalf("status = %+v", st)
	}
	r.until(t, adapter.EventJoined, ceilID, nil)
	r.until(t, adapter.EventAvailability, ceilID, func(ev adapter.Event) bool { return ev.Available })
	v := r.state(t, ceilID, "light", func(v adapter.Value) bool { return v.State == "off" })
	if v.Attributes["color_mode"] != "color_temp" || v.Attributes["color_temp_kelvin"] != 4000 || v.Attributes["brightness_pct"] != 50 {
		t.Fatalf("ceiling light = %+v", v)
	}
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return ev.Available })

	devs := r.a.Devices()
	slices.SortFunc(devs, func(a, b adapter.Device) int { return strings.Compare(a.ID, b.ID) })
	if len(devs) != 2 || devs[1].ID != ceilID || devs[1].Model != "ceilb" || devs[1].Manufacturer != "Yeelight" || !devs[1].Supported ||
		devs[1].PowerSource != adapter.PowerMains || len(devs[1].Capabilities) != 2 {
		t.Fatalf("devices = %+v", devs)
	}
	main, amb := devs[1].Capabilities[0], devs[1].Capabilities[1]
	if main.Key != "light" || amb.Key != "ambient" || amb.Label != "Ambient" ||
		!slices.Equal(main.Attributes["supported_color_modes"].([]string), []string{"color_temp"}) ||
		main.Attributes["min_color_temp_kelvin"] != 2700 ||
		!slices.Equal(amb.Attributes["supported_color_modes"].([]string), []string{"color_temp", "rgb"}) ||
		amb.Attributes["min_color_temp_kelvin"] != 1700 {
		t.Fatalf("ceiling capabilities = %+v", devs[1].Capabilities)
	}
	if bc := devs[0].Capabilities; len(bc) != 1 || !slices.Equal(bc[0].Attributes["supported_color_modes"].([]string), []string{"color_temp", "rgb"}) {
		t.Fatalf("bulb capabilities = %+v", bc)
	}

	// turn_on from off: power first, then the values; the device pushes the result.
	if err := r.a.Command(ctx, cmd(ceilID, "light", "turn_on", map[string]any{"brightness_pct": 40, "color_temp_kelvin": 3000})); err != nil {
		t.Fatal(err)
	}
	if got := ceil.Calls(); !slices.Equal(got[len(got)-3:], []string{"set_power", "set_ct_abx", "set_bright"}) {
		t.Fatalf("calls = %v", got)
	}
	v = r.state(t, ceilID, "light", func(v adapter.Value) bool { return v.Attributes["brightness_pct"] == 40 })
	if v.State != "on" || v.Attributes["color_temp_kelvin"] != 3000 {
		t.Fatalf("after turn_on = %+v", v)
	}

	// The ambient light takes a colour; already-on lights get no set_power.
	if err := r.a.Command(ctx, cmd(ceilID, "ambient", "turn_on", map[string]any{"rgb": []any{255.0, 0.0, 128.0}})); err != nil {
		t.Fatal(err)
	}
	v = r.state(t, ceilID, "ambient", func(v adapter.Value) bool { return v.Attributes["color_mode"] == "rgb" })
	if v.State != "on" || !slices.Equal(v.Attributes["rgb"].([]int), []int{255, 0, 128}) {
		t.Fatalf("ambient = %+v", v)
	}
	if err := r.a.Command(ctx, cmd(ceilID, "light", "turn_on", map[string]any{"brightness_pct": 70})); err != nil {
		t.Fatal(err)
	}
	if got := ceil.Calls(); got[len(got)-1] != "set_bright" || got[len(got)-2] == "set_power" {
		t.Fatalf("calls = %v", got)
	}

	// A change made at the device (wall switch, vendor app) comes in as a push.
	ceil.Set(map[string]string{"power": "off"})
	r.state(t, ceilID, "light", func(v adapter.Value) bool { return v.State == "off" })

	// toggle, turn_off with a transition, brightness 0.
	if err := r.a.Command(ctx, cmd(bulbID, "light", "toggle", nil)); err != nil {
		t.Fatal(err)
	}
	r.state(t, bulbID, "light", func(v adapter.Value) bool { return v.State == "on" })
	if err := r.a.Command(ctx, cmd(bulbID, "light", "turn_on", map[string]any{"brightness_pct": 0})); err != nil {
		t.Fatal(err)
	}
	r.state(t, bulbID, "light", func(v adapter.Value) bool { return v.State == "off" })

	// Errors.
	if err := r.a.Command(ctx, cmd(ceilID, "nightlight", "turn_on", nil)); !errors.Is(err, adapter.ErrUnknownDevice) {
		t.Fatalf("unknown light = %v", err)
	}
	if err := r.a.Command(ctx, cmd(ceilID, "light", "turn_on", map[string]any{"rgb": []any{1.0, 2.0, 3.0}})); !errors.Is(err, adapter.ErrNotSupported) {
		t.Fatalf("rgb on a white light = %v", err)
	}
	if err := r.a.Command(ctx, cmd("0x0000000000000001", "light", "turn_on", nil)); !errors.Is(err, adapter.ErrUnknownDevice) {
		t.Fatalf("unknown device = %v", err)
	}
	bulb.Fail("toggle", "general error")
	if err := r.a.Command(ctx, cmd(bulbID, "light", "toggle", nil)); !errors.Is(err, adapter.ErrRejected) {
		t.Fatalf("refused = %v", err)
	}

	// Pairing closes on its own.
	r.clk.Advance(time.Minute)
	r.until(t, adapter.EventStatus, "", func(adapter.Event) bool { return !r.a.Status().PermitJoin })
}

func TestOfflineAndBack(t *testing.T) {
	bulb := fake.NewDevice(bulbID, "color4")
	r := start(t, nil, bulb)
	if err := r.a.PermitJoin(context.Background(), 60); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return ev.Available })

	// Power cut: the connection drops, the device goes offline.
	bulb.Stop()
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return !ev.Available })
	if err := r.a.Command(context.Background(), cmd(bulbID, "light", "toggle", nil)); !errors.Is(err, adapter.ErrUnknownDevice) {
		t.Fatalf("command while offline = %v", err)
	}

	// Back with a new address: the next search finds it and it reconnects.
	if err := bulb.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(DefaultSearchEvery)
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return ev.Available })
}

func TestHeartbeatDetectsSilentDevice(t *testing.T) {
	bulb := fake.NewDevice(bulbID, "color4")
	r := start(t, nil, bulb)
	if err := r.a.PermitJoin(context.Background(), 60); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return ev.Available })
	bulb.Fail("get_prop", "busy") // answers, but with an error: the heartbeat fails
	// Advance until the heartbeat has run; its timer may not be set yet.
	for range 100 {
		r.clk.Advance(DefaultHeartbeat)
		time.Sleep(10 * time.Millisecond)
		for len(r.a.Events()) > 0 {
			ev := <-r.a.Events()
			if ev.Kind == adapter.EventAvailability && ev.DeviceID == bulbID && !ev.Available {
				return
			}
		}
	}
	t.Fatal("the heartbeat didn't take the device offline")
}

func TestKnownDevicesAndRemove(t *testing.T) {
	ceil := fake.NewDevice(ceilID, "ceilb")
	known := []adapter.Device{{ID: ceilID, Manufacturer: "Yeelight", Model: "ceilb", Supported: true, Interview: adapter.InterviewSuccessful,
		Capabilities: []adapter.Capability{
			{Key: "light", Domain: "light", Attributes: map[string]any{"supported_color_modes": []any{"color_temp"}}},
			{Key: "ambient", Domain: "light", Label: "Ambient"},
		}}}
	r := start(t, known, ceil)

	// Listed at once, offline until found; found without pairing.
	if d := r.a.Devices(); len(d) != 1 || d[0].ID != ceilID || len(d[0].Capabilities) != 2 {
		t.Fatalf("devices = %+v", d)
	}
	r.until(t, adapter.EventAvailability, ceilID, func(ev adapter.Event) bool { return !ev.Available })
	r.until(t, adapter.EventAvailability, ceilID, func(ev adapter.Event) bool { return ev.Available })
	r.state(t, ceilID, "ambient", func(v adapter.Value) bool { return v.State == "off" })

	// Removing forgets it; it doesn't come back until pairing opens.
	if err := r.a.RemoveDevice(context.Background(), ceilID, false); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventLeft, ceilID, nil)
	if len(r.a.Devices()) != 0 {
		t.Fatal("still listed")
	}
	r.clk.Advance(DefaultSearchEvery)
	if err := r.a.RemoveDevice(context.Background(), ceilID, false); err != nil {
		t.Fatal("removing an unknown device should be a no-op")
	}
	if err := r.a.PermitJoin(context.Background(), 30); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventJoined, ceilID, nil)
}

func TestRateLimit(t *testing.T) {
	bulb := fake.NewDevice(bulbID, "color4")
	r := start(t, nil, bulb)
	ctx := context.Background()
	if err := r.a.PermitJoin(ctx, 60); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventAvailability, bulbID, func(ev adapter.Event) bool { return ev.Available })
	for i := range defaultBurst {
		if err := r.a.Command(ctx, cmd(bulbID, "light", "toggle", nil)); err != nil {
			t.Fatalf("command %d: %v", i, err)
		}
	}
	done := make(chan error, 1)
	before := r.clk.Pending()
	go func() { done <- r.a.Command(ctx, cmd(bulbID, "light", "toggle", nil)) }()
	for r.clk.Pending() == before { // the sixth waits for a token
		time.Sleep(time.Millisecond)
	}
	select {
	case err := <-done:
		t.Fatalf("sixth command didn't wait: %v", err)
	default:
	}
	r.clk.Advance(defaultRefill)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestParseAdvert(t *testing.T) {
	d := fake.NewDevice("0x158AE1E4", "color4")
	if err := d.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer d.Stop()
	for _, notify := range []bool{false, true} {
		ad, ok := parseAdvert(d.Advert(notify))
		if !ok || ad.ID != bulbID || ad.Addr != d.Addr() || ad.Model != "color4" || ad.FW != "39" || !slices.Contains(ad.Support, "set_rgb") {
			t.Fatalf("advert = %+v, %v", ad, ok)
		}
	}
	for _, bad := range []string{"", "HTTP/1.1 200 OK\r\nid: 0x1\r\n", "Location: yeelight://1.2.3.4:55443\r\nid: zz\r\n",
		"Location: http://1.2.3.4\r\nid: 0x1\r\n", "Location: yeelight://nohost\r\nid: 0x1\r\n"} {
		if _, ok := parseAdvert([]byte(bad)); ok {
			t.Fatalf("parsed %q", bad)
		}
	}
}

func TestPlan(t *testing.T) {
	support := fake.SupportColor4
	calls, err := mainLight.plan(cmd(bulbID, "light", "turn_on", map[string]any{"rgb": []int{1, 2, 3}, "transition": 1.5}), support, false)
	if err != nil || len(calls) != 2 || calls[0].method != "set_power" || calls[1].method != "set_rgb" ||
		calls[1].params[0] != 0x010203 || calls[1].params[1] != "smooth" || calls[1].params[2] != 1500 {
		t.Fatalf("calls = %+v, %v", calls, err)
	}
	calls, _ = mainLight.plan(cmd(bulbID, "light", "turn_on", map[string]any{"transition": 0.001}), support, true)
	if len(calls) != 1 || calls[0].method != "set_power" || calls[0].params[2] != 30 {
		t.Fatalf("calls = %+v", calls)
	}
	calls, _ = mainLight.plan(cmd(bulbID, "light", "turn_on", map[string]any{"color_temp_kelvin": 9000}), support, true)
	if calls[0].params[0] != maxKelvin {
		t.Fatalf("kelvin not clamped: %+v", calls)
	}
	calls, _ = ambientLight.plan(cmd(ceilID, "ambient", "turn_off", nil), fake.SupportCeilb, true)
	if calls[0].method != "bg_set_power" || calls[0].params[0] != "off" || calls[0].params[1] != "sudden" {
		t.Fatalf("calls = %+v", calls)
	}
	plain := []string{"get_prop", "set_power", "toggle"}
	for _, c := range []adapter.Command{
		cmd(bulbID, "light", "turn_on", map[string]any{"brightness_pct": 10}),
		cmd(bulbID, "light", "turn_on", map[string]any{"color_temp_kelvin": 3000}),
		cmd(bulbID, "light", "turn_on", map[string]any{"rgb": "red"}),
		cmd(bulbID, "light", "flash", nil),
	} {
		if _, err := mainLight.plan(c, plain, true); !errors.Is(err, adapter.ErrNotSupported) {
			t.Fatalf("%+v = %v", c, err)
		}
	}
	if modes := mainLight.colorModes(plain); !slices.Equal(modes, []string{"onoff"}) {
		t.Fatalf("modes = %v", modes)
	}
	if modes := mainLight.colorModes([]string{"set_power", "set_bright"}); !slices.Equal(modes, []string{"brightness"}) {
		t.Fatalf("modes = %v", modes)
	}
}

func TestValue(t *testing.T) {
	c := mainLight.capability("color4", fake.SupportColor4)
	v := mainLight.value(map[string]string{"power": "on", "bright": "80", "color_mode": "3", "hue": "120", "sat": "100"}, c)
	if v.State != "on" || v.Attributes["color_mode"] != "rgb" || !slices.Equal(v.Attributes["rgb"].([]int), []int{0, 255, 0}) {
		t.Fatalf("hsv = %+v", v)
	}
	ceil := mainLight.capability("ceilb", fake.SupportCeilb)
	v = mainLight.value(map[string]string{"power": "on", "bright": "100", "active_mode": "1", "nl_br": "5", "color_mode": "2", "ct": "2700"}, ceil)
	if v.Attributes["brightness_pct"] != 5 {
		t.Fatalf("moonlight = %+v", v)
	}
	onoff := mainLight.capability("mono", []string{"set_power"})
	if v := mainLight.value(map[string]string{"power": "off"}, onoff); v.State != "off" || v.Attributes["color_mode"] != "onoff" {
		t.Fatalf("onoff = %+v", v)
	}
	for h, want := range map[float64][]int{0: {255, 0, 0}, 60: {255, 255, 0}, 180: {0, 255, 255}, 240: {0, 0, 255}, 300: {255, 0, 255}} {
		if got := hsvRGB(h, 1); !slices.Equal(got, want) {
			t.Fatalf("hsv %v = %v", h, got)
		}
	}
}

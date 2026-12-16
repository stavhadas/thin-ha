package sensibo

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
	fake "github.com/stavhadas/thin-ha/sim/sensibo"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const key = "test-key"

var epoch = time.Date(2027, 4, 2, 19, 0, 0, 0, time.UTC)

type rig struct {
	a    *Adapter
	clk  *clock.Fake
	srv  *fake.Server
	held []adapter.Event
}

func start(t *testing.T, apiKey string, known []adapter.Device, pods ...*fake.Pod) *rig {
	t.Helper()
	r := &rig{clk: clock.NewFake(epoch), srv: fake.NewServer(key, pods...)}
	if err := r.srv.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.srv.Stop)
	r.a = New(Options{Clock: r.clk, Known: known, Key: apiKey, BaseURL: r.srv.BaseURL(), RequestTimeout: 3 * time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.a.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
		for range r.a.Events() { // drained and closed
		}
	})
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

func (r *rig) ready(t *testing.T) {
	t.Helper()
	r.until(t, adapter.EventStatus, "", func(adapter.Event) bool { return r.a.Status().State == adapter.StatusReady })
}

func (r *rig) value(t *testing.T, device, key string, cond func(adapter.Value) bool) adapter.Value {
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

// poll advances the clock to the next poll and waits for it to be read.
func (r *rig) poll(t *testing.T) {
	t.Helper()
	r.waitTimers(t, 1)
	r.clk.Advance(DefaultPollEvery)
}

// waitTimers waits until at least n clock timers are pending.
func (r *rig) waitTimers(t *testing.T, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for r.clk.Pending() < n {
		if time.Now().After(deadline) {
			t.Fatalf("pending timers = %d, want %d", r.clk.Pending(), n)
		}
		time.Sleep(time.Millisecond)
	}
}

// command runs a command, firing the coalesce timer it waits for.
func (r *rig) command(t *testing.T, cmds ...adapter.Command) []error {
	t.Helper()
	errs := make([]chan error, len(cmds))
	before := r.clk.Pending()
	for i, c := range cmds {
		errs[i] = make(chan error, 1)
		go func() { errs[i] <- r.a.Command(context.Background(), c) }()
		if i == 0 {
			r.waitTimers(t, before+1)
		}
	}
	time.Sleep(20 * time.Millisecond) // the later commands join the batch
	r.clk.Advance(DefaultCoalesce)
	out := make([]error, len(cmds))
	for i := range cmds {
		select {
		case out[i] = <-errs[i]:
		case <-time.After(3 * time.Second):
			t.Fatal("command didn't return")
		}
	}
	return out
}

func cmd(dev, key, name string, params map[string]any) adapter.Command {
	return adapter.Command{DeviceID: dev, Key: key, Name: name, Params: params}
}

func TestPairAndControl(t *testing.T) {
	office, bedroom := fake.NewPod("JisXKeqk", "office"), fake.NewPod("AiVCFK4r", "bedroom")
	r := start(t, key, nil, office, bedroom)
	r.ready(t)
	ctx := context.Background()
	if len(r.a.Devices()) != 0 {
		t.Fatal("devices added before pairing")
	}
	if err := r.a.PermitJoin(ctx, 60); err != nil {
		t.Fatal(err)
	}
	id := DeviceID("JisXKeqk")
	r.until(t, adapter.EventJoined, id, nil)
	r.until(t, adapter.EventJoined, DeviceID("AiVCFK4r"), nil)
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return ev.Available })
	v := r.value(t, id, keyClimate, func(v adapter.Value) bool { return v.State == "off" })
	if v.Attributes["current_temperature"] != 21.5 || v.Attributes["target_temperature"] != 23.0 || v.Attributes["fan_mode"] != "auto" ||
		!reflect.DeepEqual(v.Attributes["fan_modes"], []string{"low", "medium", "high", "auto"}) {
		t.Fatalf("climate = %+v", v)
	}
	devs := r.a.Devices()
	if len(devs) != 2 || devs[0].Name != "office" && devs[1].Name != "office" || devs[0].Manufacturer != "Sensibo" {
		t.Fatalf("devices = %+v", devs)
	}
	if keys := capKeys(devs[0]); !reflect.DeepEqual(keys, []string{"climate", "temperature", "humidity", "display"}) {
		t.Fatalf("capabilities = %v", keys)
	}

	// Commands to one pod within the coalesce window go out as one state.
	errs := r.command(t,
		cmd(id, keyClimate, "set_mode", map[string]any{"mode": "cool"}),
		cmd(id, keyClimate, "set_temperature", map[string]any{"temperature": 24.4}),
		cmd(id, keyClimate, "set_fan_mode", map[string]any{"fan_mode": "high"}))
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if posts := r.srv.Posts(); len(posts) != 1 {
		t.Fatalf("posts = %v", posts)
	}
	st := r.srv.Pod("JisXKeqk")
	if st["on"] != true || st["mode"] != "cool" || st["targetTemperature"] != 24.0 || st["fanLevel"] != "high" {
		t.Fatalf("pod state = %v", st)
	}
	r.value(t, id, keyClimate, func(v adapter.Value) bool {
		return v.State == "cool" && v.Attributes["target_temperature"] == 24.0 && v.Attributes["fan_mode"] == "high"
	})

	// The display light is a switch.
	if errs := r.command(t, cmd(id, keyDisplay, "toggle", nil)); errs[0] != nil {
		t.Fatal(errs[0])
	}
	if r.srv.Pod("JisXKeqk")["light"] != "off" {
		t.Fatal("display not toggled")
	}
	// Auto mode has no target temperature on this remote.
	if errs := r.command(t, cmd(id, keyClimate, "set_mode", map[string]any{"mode": "auto"})); errs[0] != nil {
		t.Fatal(errs[0])
	}
	if err := r.a.Command(ctx, cmd(id, keyClimate, "set_temperature", map[string]any{"temperature": 22.0})); !errors.Is(err, adapter.ErrNotSupported) {
		t.Fatalf("set_temperature in auto: %v", err)
	}
	if err := r.a.Command(ctx, cmd("0x0000000000000001", keyClimate, "set_mode", map[string]any{"mode": "off"})); !errors.Is(err, adapter.ErrUnknownDevice) {
		t.Fatalf("unknown device: %v", err)
	}
}

func capKeys(d adapter.Device) []string {
	var out []string
	for _, c := range d.Capabilities {
		out = append(out, c.Key)
	}
	return out
}

func TestCredential(t *testing.T) {
	r := start(t, "", nil, fake.NewPod("JisXKeqk", "office"))
	r.until(t, adapter.EventStatus, "", func(adapter.Event) bool {
		st := r.a.Status()
		return st.State == adapter.StatusDown && st.Reason == ReasonNoCredential
	})
	ctx := context.Background()
	if r.a.HasCredential() || !errors.Is(r.a.PermitJoin(ctx, 60), adapter.ErrUnavailable) {
		t.Fatal("pairing without a key")
	}
	if err := r.a.SetCredential(ctx, "wrong"); !errors.Is(err, adapter.ErrBadCredential) {
		t.Fatalf("wrong key: %v", err)
	}
	if err := r.a.SetCredential(ctx, key); err != nil {
		t.Fatal(err)
	}
	r.ready(t)
	if !r.a.HasCredential() {
		t.Fatal("no credential")
	}
	if err := r.a.SetCredential(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if st := r.a.Status(); st.State != adapter.StatusDown || st.Reason != ReasonNoCredential {
		t.Fatalf("status = %+v", st)
	}
}

func TestOfflineOutageAndRateLimit(t *testing.T) {
	known := []adapter.Device{{ID: DeviceID("JisXKeqk"), Manufacturer: "Sensibo", Model: "skyv2"}}
	r := start(t, key, known, fake.NewPod("JisXKeqk", "office"))
	id := known[0].ID
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return !ev.Available })
	r.ready(t)
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return ev.Available })
	if d := r.a.Devices(); len(d) != 1 || len(d[0].Capabilities) != 4 {
		t.Fatalf("known device not described: %+v", d)
	}

	// The pod loses its Wi-Fi.
	r.srv.SetAlive("JisXKeqk", false)
	r.poll(t)
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return !ev.Available })
	if err := r.a.Command(context.Background(), cmd(id, keyClimate, "set_mode", map[string]any{"mode": "off"})); !errors.Is(err, adapter.ErrUnknownDevice) {
		t.Fatalf("command to an offline pod: %v", err)
	}
	r.srv.SetAlive("JisXKeqk", true)
	r.poll(t)
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return ev.Available })

	// Sensibo is down: one failed poll is tolerated, two are not.
	r.srv.SetDown(true)
	r.poll(t)
	r.poll(t)
	r.until(t, adapter.EventStatus, "", func(adapter.Event) bool { return r.a.Status().Reason == ReasonUnreachable })
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return !ev.Available })
	r.srv.SetDown(false)
	r.poll(t)
	r.ready(t)
	r.until(t, adapter.EventAvailability, id, func(ev adapter.Event) bool { return ev.Available })

	// A rate-limited command waits as asked and is sent once more.
	r.srv.RateLimit(1)
	errc := make(chan error, 1)
	before := r.clk.Pending()
	go func() {
		errc <- r.a.Command(context.Background(), cmd(id, keyClimate, "set_mode", map[string]any{"mode": "heat"}))
	}()
	r.waitTimers(t, before+1)
	r.clk.Advance(DefaultCoalesce)
	r.waitTimers(t, before+1) // the Retry-After wait
	r.clk.Advance(2 * time.Second)
	if err := <-errc; err != nil {
		t.Fatal(err)
	}
	if st := r.srv.Pod("JisXKeqk"); st["on"] != true || st["mode"] != "heat" {
		t.Fatalf("pod state = %v", st)
	}

	// Removing forgets the pod until pairing opens again.
	if err := r.a.RemoveDevice(context.Background(), id, false); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventLeft, id, nil)
	if len(r.a.Devices()) != 0 {
		t.Fatal("not removed")
	}
	if err := r.a.PermitJoin(context.Background(), 30); err != nil {
		t.Fatal(err)
	}
	r.until(t, adapter.EventJoined, id, nil)
}

func TestDeviceID(t *testing.T) {
	id := DeviceID("JisXKeqk")
	if !regexp.MustCompile(`^0x[0-9a-f]{16}$`).MatchString(id) || id != DeviceID("JisXKeqk") || id == DeviceID("AiVCFK4r") {
		t.Fatalf("DeviceID = %s", id)
	}
}

func TestErrorsHideKey(t *testing.T) {
	c := newAPI("http://127.0.0.1:1/api/v2", &http.Client{Timeout: time.Second})
	_, err := c.pods(context.Background(), "secret-key-123")
	if err == nil || strings.Contains(err.Error(), "secret-key-123") {
		t.Fatalf("err = %v", err)
	}
}

func skyPod() pod {
	m := func(temps []float64, fans ...string) modeCaps {
		c := modeCaps{FanLevels: fans, Swing: []string{"stopped", "fixedTop", "rangeFull"}, Light: []string{"on", "off"}}
		c.Temperatures = map[string]struct {
			Values []float64 `json:"values"`
		}{}
		if temps != nil {
			c.Temperatures["C"] = struct {
				Values []float64 `json:"values"`
			}{temps}
		}
		return c
	}
	p := pod{ID: "x"}
	p.Remote.Modes = map[string]modeCaps{
		"cool": m([]float64{16, 17, 18, 30}, "low", "high", "auto"),
		"heat": m([]float64{8, 16, 17, 18}, "low", "high", "auto", "strong"),
		"dry":  m([]float64{16, 17}, "low"),
		"auto": m(nil, "low", "auto"),
	}
	p.ACState = acState{"on": true, "mode": "cool", "targetTemperature": 30.0, "temperatureUnit": "C", "fanLevel": "high", "swing": "fixedTop", "light": "on", "timestamp": "x"}
	return p
}

func TestCapabilitiesAndValues(t *testing.T) {
	p := skyPod()
	caps := capabilities(p)
	want := map[string]any{"hvac_modes": []string{"off", "heat", "cool", "auto", "dry"}, "min_temp": 8.0, "max_temp": 30.0,
		"temp_step": 1.0, "fan_modes": []string{"low", "high", "auto", "strong"}, "swing_modes": []string{"stopped", "fixed_top", "range_full"}}
	if !reflect.DeepEqual(caps[0].Attributes, want) {
		t.Fatalf("climate attributes = %v", caps[0].Attributes)
	}
	vals := values(p)
	if vals[0].State != "cool" || vals[0].Attributes["swing_mode"] != "fixed_top" || vals[0].Attributes["current_temperature"] != nil {
		t.Fatalf("climate value = %+v", vals[0])
	}
	if vals[3].Key != keyDisplay || vals[3].State != "on" {
		t.Fatalf("display = %+v", vals[3])
	}
	p.ACState["temperatureUnit"], p.ACState["targetTemperature"] = "F", 75.0
	if v := values(p)[0]; v.Attributes["target_temperature"] != 24.0 {
		t.Fatalf("°F target = %v", v.Attributes["target_temperature"])
	}
	p.ACState["on"] = false
	if v := values(p)[0]; v.State != "off" {
		t.Fatalf("off = %v", v.State)
	}
	p.ACState["on"], p.ACState["mode"] = true, "fan" // a mode the remote doesn't list
	if v := values(p)[0]; v.State != "fan_only" || v.Attributes["target_temperature"] != nil {
		t.Fatalf("fan = %+v", v)
	}
}

func TestPlan(t *testing.T) {
	p := skyPod()
	c := func(key, name string, params map[string]any) adapter.Command {
		return adapter.Command{Key: key, Name: name, Params: params}
	}
	// Switching to dry fits the target and the fan speed to the new mode.
	st, err := plan(p, p.ACState, c(keyClimate, "set_mode", map[string]any{"mode": "dry"}))
	if err != nil || st["mode"] != "dry" || st["targetTemperature"] != 17.0 || st["fanLevel"] != "low" || st["swing"] != "fixedTop" {
		t.Fatalf("dry: %v %v", st, err)
	}
	if _, ok := st["timestamp"]; ok {
		t.Fatal("timestamp sent back")
	}
	if p.ACState["mode"] != "cool" {
		t.Fatal("plan changed its input")
	}
	st, _ = plan(p, p.ACState, c(keyClimate, "set_mode", map[string]any{"mode": "off"}))
	if st["on"] != false || st["mode"] != "cool" {
		t.Fatalf("off: %v", st)
	}
	st, _ = plan(p, p.ACState, c(keyClimate, "set_temperature", map[string]any{"temperature": 25.0}))
	if st["targetTemperature"] != 30.0 || st["temperatureUnit"] != "C" {
		t.Fatalf("nearest: %v", st)
	}
	st, _ = plan(p, p.ACState, c(keyClimate, "set_swing_mode", map[string]any{"swing_mode": "range_full"}))
	if st["swing"] != "rangeFull" {
		t.Fatalf("swing: %v", st)
	}
	for _, bad := range []adapter.Command{
		c(keyClimate, "set_mode", map[string]any{"mode": "fan_only"}),
		c(keyClimate, "set_fan_mode", map[string]any{"fan_mode": "strong"}), // heat only
		c(keyClimate, "set_swing_horizontal_mode", map[string]any{"swing_horizontal_mode": "fixed_left"}),
		c(keyTemperature, "turn_on", nil),
	} {
		if _, err := plan(p, p.ACState, bad); !errors.Is(err, adapter.ErrNotSupported) {
			t.Errorf("%s %v: %v", bad.Name, bad.Params, err)
		}
	}
	for name, want := range map[string]string{"turn_off": "off", "turn_on": "on", "toggle": "off"} {
		if st, _ := plan(p, p.ACState, c(keyDisplay, name, nil)); st["light"] != want {
			t.Errorf("display %s: %v", name, st["light"])
		}
	}
	if snake("fixedCenterLeft") != "fixed_center_left" || nearest([]float64{16, 18}, 17) != 16 {
		t.Fatal("helpers")
	}
}

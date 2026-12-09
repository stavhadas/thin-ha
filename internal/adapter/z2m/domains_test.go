package z2m

import (
	"errors"
	"reflect"
	"testing"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

func TestColorLight(t *testing.T) {
	c := fixtureCaps(t, "generic-color-light")[0]
	if !reflect.DeepEqual(c.Attributes["supported_color_modes"], []string{"color_temp", "rgb"}) || c.color != "color" {
		t.Fatalf("caps = %+v", c)
	}
	v, ok := c.value(map[string]any{"state": "ON", "brightness": 254.0, "color_mode": "xy", "color": map[string]any{"x": 0.6915, "y": 0.3083}}, epoch)
	rgb := v.Attributes["rgb"].([]int)
	if !ok || v.Attributes["color_mode"] != "rgb" || rgb[0] != 255 || rgb[1] > 40 || rgb[2] > 40 {
		t.Fatalf("xy = %+v", v)
	}
	v, _ = c.value(map[string]any{"state": "ON", "color_mode": "color_temp", "color_temp": 250.0}, epoch)
	if v.Attributes["color_mode"] != "color_temp" || v.Attributes["color_temp_kelvin"] != 4000 {
		t.Fatalf("ct = %+v", v)
	}
	v, _ = c.value(map[string]any{"state": "ON", "color_mode": "hs", "color": map[string]any{"hue": 240.0, "saturation": 100.0}}, epoch)
	if !reflect.DeepEqual(v.Attributes["rgb"], []int{0, 0, 255}) {
		t.Fatalf("hs = %+v", v)
	}
	// A report with only the brightness still counts.
	if _, ok := c.value(map[string]any{"brightness": 3.0}, epoch); !ok {
		t.Fatal("brightness-only report ignored")
	}

	p, err := c.payload(adapter.Command{Name: "turn_on", Params: map[string]any{"rgb": []any{255.0, 300.0, -1.0}}})
	if err != nil || !reflect.DeepEqual(p, map[string]any{"state": "ON", "color": map[string]any{"r": 255, "g": 255, "b": 0}}) {
		t.Fatalf("rgb payload = %v, %v", p, err)
	}
	for _, bad := range []any{"red", []any{1.0, 2.0}, []any{1.0, "x", 3.0}} {
		if _, err := c.payload(adapter.Command{Name: "turn_on", Params: map[string]any{"rgb": bad}}); !errors.Is(err, adapter.ErrNotSupported) {
			t.Fatalf("rgb %v = %v", bad, err)
		}
	}
}

func TestColorConversions(t *testing.T) {
	for _, c := range []struct {
		h, s float64
		want []int
	}{{0, 100, []int{255, 0, 0}}, {60, 100, []int{255, 255, 0}}, {120, 100, []int{0, 255, 0}}, {180, 100, []int{0, 255, 255}},
		{300, 100, []int{255, 0, 255}}, {-60, 100, []int{255, 0, 255}}, {0, 0, []int{255, 255, 255}}} {
		if got := hsToRGB(c.h, c.s); !reflect.DeepEqual(got, c.want) {
			t.Errorf("hs(%v,%v) = %v, want %v", c.h, c.s, got, c.want)
		}
	}
	if got := xyToRGB(0.3127, 0.329); got[0] < 240 || got[1] < 240 || got[2] < 240 { // D65 white
		t.Errorf("white = %v", got)
	}
	if got := xyToRGB(0.3, 0); !reflect.DeepEqual(got, []int{255, 255, 255}) {
		t.Errorf("y=0 = %v", got)
	}
	if got, ok := colorRGB(map[string]any{"r": 1.0, "g": 2.0, "b": 3.0}); !ok || !reflect.DeepEqual(got, []int{1, 2, 3}) {
		t.Errorf("rgb object = %v", got)
	}
	for _, bad := range []any{nil, "x", map[string]any{}} {
		if _, ok := colorRGB(bad); ok {
			t.Errorf("colorRGB(%v) ok", bad)
		}
	}
}

func TestCover(t *testing.T) {
	caps := fixtureCaps(t, "generic-cover")
	c := caps[0]
	if c.Key != "cover" || c.Domain != "cover" || c.Attributes["supports_position"] != true || len(caps) != 2 {
		t.Fatalf("caps = %+v", caps)
	}
	for _, tc := range []struct {
		p     map[string]any
		state any
		pos   any
	}{
		{map[string]any{"state": "OPEN", "position": 100.0, "moving": "STOP"}, "open", 100},
		{map[string]any{"state": "CLOSE", "position": 0.0}, "closed", 0},
		{map[string]any{"position": 40.0}, "open", 40},
		{map[string]any{"position": 0.0}, "closed", 0},
		{map[string]any{"state": "OPEN", "position": 40.0, "moving": "DOWN"}, "closing", 40},
		{map[string]any{"state": "CLOSE", "position": 10.0, "moving": "UP"}, "opening", 10},
	} {
		v, ok := c.value(tc.p, epoch)
		if !ok || v.State != tc.state || v.Attributes["position"] != tc.pos {
			t.Errorf("%v → %+v", tc.p, v)
		}
	}
	for cmd, want := range map[string]map[string]any{"open": {"state": "OPEN"}, "close": {"state": "CLOSE"}, "stop": {"state": "STOP"}} {
		if p, err := c.payload(adapter.Command{Name: cmd}); err != nil || !reflect.DeepEqual(p, want) {
			t.Errorf("%s = %v, %v", cmd, p, err)
		}
	}
	if p, _ := c.payload(adapter.Command{Name: "set_position", Params: map[string]any{"position": 140.0}}); p["position"] != 100 {
		t.Errorf("set_position = %v", p)
	}
	noPos := mapCover(expose{Type: "cover", Features: []expose{{Name: "state", Property: "state"}}})
	if noPos.Attributes["supports_position"] != false {
		t.Fatalf("no position = %+v", noPos)
	}
	for _, cmd := range []adapter.Command{{Name: "set_position", Params: map[string]any{"position": 5.0}}, {Name: "turn_on"}} {
		if _, err := noPos.payload(cmd); !errors.Is(err, adapter.ErrNotSupported) {
			t.Errorf("%s = %v", cmd.Name, err)
		}
	}
	if _, err := (&capMap{Capability: adapter.Capability{Domain: "cover"}}).payload(adapter.Command{Name: "open"}); !errors.Is(err, adapter.ErrNotSupported) {
		t.Errorf("stateless open = %v", err)
	}
}

func TestClimate(t *testing.T) {
	caps := fixtureCaps(t, "generic-trv")
	c := caps[0]
	want := map[string]any{"hvac_modes": []string{"off", "heat", "auto"}, "min_temp": 5.0, "max_temp": 30.0, "temp_step": 0.5}
	if c.Key != "climate" || !reflect.DeepEqual(c.Attributes, want) || len(caps) != 3 {
		t.Fatalf("caps = %+v", caps)
	}
	v, ok := c.value(map[string]any{"occupied_heating_setpoint": 21.0, "local_temperature": 19.5, "system_mode": "heat", "running_state": "heat"}, epoch)
	if !ok || v.State != "heat" || v.Attributes["current_temperature"] != 19.5 || v.Attributes["target_temperature"] != 21.0 || v.Attributes["hvac_action"] != "heating" {
		t.Fatalf("heat = %+v", v)
	}
	v, _ = c.value(map[string]any{"system_mode": "off", "running_state": "idle"}, epoch)
	if v.State != "off" || v.Attributes["hvac_action"] != "off" {
		t.Fatalf("off = %+v", v)
	}
	v, _ = c.value(map[string]any{"system_mode": "weird", "running_state": "idle"}, epoch)
	if v.State != nil || v.Attributes["hvac_action"] != "idle" {
		t.Fatalf("weird = %+v", v)
	}
	if v, ok := c.value(map[string]any{"local_temperature": 18.0}, epoch); !ok || v.Attributes["current_temperature"] != 18.0 {
		t.Fatalf("temperature only = %+v", v)
	}

	for _, tc := range []struct {
		cmd  adapter.Command
		want map[string]any
		err  error
	}{
		{adapter.Command{Name: "set_temperature", Params: map[string]any{"temperature": 21.3}}, map[string]any{"occupied_heating_setpoint": 21.5}, nil},
		{adapter.Command{Name: "set_temperature", Params: map[string]any{"temperature": 35.0}}, map[string]any{"occupied_heating_setpoint": 30.0}, nil},
		{adapter.Command{Name: "set_mode", Params: map[string]any{"mode": "auto"}}, map[string]any{"system_mode": "auto"}, nil},
		{adapter.Command{Name: "set_mode", Params: map[string]any{"mode": "cool"}}, nil, adapter.ErrNotSupported},
		{adapter.Command{Name: "set_temperature"}, nil, adapter.ErrNotSupported},
		{adapter.Command{Name: "turn_on"}, nil, adapter.ErrNotSupported},
	} {
		p, err := c.payload(tc.cmd)
		if !errors.Is(err, tc.err) || !reflect.DeepEqual(p, tc.want) {
			t.Errorf("%+v = %v, %v", tc.cmd, p, err)
		}
	}

	// A thermostat with only a setpoint heats, and its state is always heat.
	simple := mapClimate(expose{Type: "climate", Features: []expose{{Name: "current_heating_setpoint", Property: "current_heating_setpoint"}}})
	if simple.state != "current_heating_setpoint" || !reflect.DeepEqual(simple.hvacModes, []string{"heat"}) {
		t.Fatalf("simple = %+v", simple)
	}
	if v, _ := simple.value(map[string]any{"current_heating_setpoint": 20.0}, epoch); v.State != "heat" || v.Attributes["hvac_action"] != "idle" {
		t.Fatalf("simple value = %+v", v)
	}
	if _, err := simple.payload(adapter.Command{Name: "set_mode", Params: map[string]any{"mode": "heat"}}); !errors.Is(err, adapter.ErrNotSupported) {
		t.Fatalf("simple set_mode = %v", err)
	}
}

func TestLock(t *testing.T) {
	caps := fixtureCaps(t, "generic-lock")
	c := caps[0]
	if c.Key != "lock" || c.Domain != "lock" || len(caps) != 3 {
		t.Fatalf("caps = %+v", caps)
	}
	for _, tc := range []struct {
		p     map[string]any
		state any
	}{
		{map[string]any{"state": "LOCK", "lock_state": "locked"}, "locked"},
		{map[string]any{"state": "UNLOCK", "lock_state": "unlocked"}, "unlocked"},
		{map[string]any{"state": "LOCK", "lock_state": "not_fully_locked"}, "jammed"},
		{map[string]any{"state": "??"}, nil},
	} {
		if v, ok := c.value(tc.p, epoch); !ok || v.State != tc.state {
			t.Errorf("%v → %+v", tc.p, v)
		}
	}
	if p, _ := c.payload(adapter.Command{Name: "unlock"}); p["state"] != "UNLOCK" {
		t.Errorf("unlock = %v", p)
	}
	if p, _ := c.payload(adapter.Command{Name: "lock"}); p["state"] != "LOCK" {
		t.Errorf("lock = %v", p)
	}
	if _, err := c.payload(adapter.Command{Name: "open"}); !errors.Is(err, adapter.ErrNotSupported) {
		t.Errorf("open = %v", err)
	}
	if m := mapLock(expose{Type: "lock", Endpoint: "l1", Features: []expose{{Name: "state", Property: "state_l1"}}}); m.Key != "lock_l1" || m.valueOn != "LOCK" {
		t.Errorf("endpoint lock = %+v", m)
	}
}

package z2m

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/sim"
)

// fixtureCaps maps a sim fixture's exposes (testing.md §5.4: fixtures are
// the source of truth for adapter tests).
func fixtureCaps(t *testing.T, name string) []capMap {
	t.Helper()
	b, err := sim.Builtin.ReadFile("fixtures/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Device bridgeDevice `json:"device"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	f.Device.IEEE = "0x0000000000000001"
	return toDevice(f.Device).caps
}

func TestMapFixtures(t *testing.T) {
	type want struct {
		key, domain, class, label, state string
		hidden                           bool
	}
	lqi := want{"linkquality", "sensor", "signal_strength", "Signal strength", "linkquality", true}
	battery := want{"battery", "sensor", "battery", "Battery", "battery", true}
	cases := map[string][]want{
		"tuya-ts0011": {{"switch", "switch", "", "", "state", false}, lqi},
		"tuya-ts0012": {{"switch_left", "switch", "", "Left", "state_left", false}, {"switch_right", "switch", "", "Right", "state_right", false}, lqi},
		"tuya-ts0044": {battery, {"voltage", "sensor", "voltage", "Voltage", "voltage", true},
			{"action", "event", "button", "Button", "action", false}, lqi},
		"generic-light":   {{"light", "light", "", "", "state", false}, lqi},
		"generic-contact": {{"contact", "binary_sensor", "contact", "Contact", "contact", false}, battery, lqi},
		"generic-climate-sensor": {{"temperature", "sensor", "temperature", "Temperature", "temperature", false},
			{"humidity", "sensor", "humidity", "Humidity", "humidity", false}, {"pressure", "sensor", "pressure", "Pressure", "pressure", false},
			battery, {"voltage", "sensor", "voltage", "Voltage", "voltage", true}, lqi},
		"generic-motion": {{"occupancy", "binary_sensor", "occupancy", "Occupancy", "occupancy", false},
			{"illuminance", "sensor", "illuminance", "Illuminance", "illuminance", false}, battery, lqi},
		"generic-plug": {{"switch", "switch", "", "", "state", false}, {"power", "sensor", "power", "Power", "power", false},
			{"energy", "sensor", "energy", "Energy", "energy", false}, {"voltage", "sensor", "voltage", "Voltage", "voltage", false},
			{"current", "sensor", "current", "Current", "current", false}, lqi},
		"generic-leak":  {{"water_leak", "binary_sensor", "water_leak", "Water leak", "water_leak", false}, battery, lqi},
		"generic-smoke": {{"smoke", "binary_sensor", "smoke", "Smoke", "smoke", false}, {"battery_low", "binary_sensor", "battery_low", "Battery low", "battery_low", true}, lqi},
	}
	for fixture, wants := range cases {
		caps := fixtureCaps(t, fixture)
		if len(caps) != len(wants) {
			t.Fatalf("%s: %d caps, want %d: %+v", fixture, len(caps), len(wants), caps)
		}
		for i, w := range wants {
			c := caps[i]
			if c.Key != w.key || c.Domain != w.domain || c.DeviceClass != w.class || c.Label != w.label || c.state != w.state || c.Hidden != w.hidden {
				t.Errorf("%s[%d] = %+v, want %+v", fixture, i, c, w)
			}
		}
	}
	light := fixtureCaps(t, "generic-light")[0]
	wantAttrs := map[string]any{"supported_color_modes": []string{"color_temp"}, "min_color_temp_kelvin": 2203, "max_color_temp_kelvin": 6536}
	if !reflect.DeepEqual(light.Attributes, wantAttrs) {
		t.Fatalf("light attributes = %v", light.Attributes)
	}
}

func TestValues(t *testing.T) {
	light := fixtureCaps(t, "generic-light")[0]
	v, ok := light.value(map[string]any{"state": "ON", "brightness": 127.0, "color_temp": 370.0}, epoch)
	if !ok || v.State != "on" || v.Attributes["brightness_pct"] != 50 || v.Attributes["color_temp_kelvin"] != 2703 ||
		v.Attributes["color_mode"] != "color_temp" || v.Attributes["max_color_temp_kelvin"] != 6536 {
		t.Fatalf("light = %+v", v)
	}
	if _, ok := light.value(map[string]any{"linkquality": 3.0}, epoch); ok {
		t.Fatal("unrelated payload mapped")
	}
	if v, _ := light.value(map[string]any{"state": "WEIRD"}, epoch); v.State != nil {
		t.Fatalf("undeclared value = %v", v.State)
	}

	contact := fixtureCaps(t, "generic-contact")[0]
	for raw, want := range map[bool]string{true: "off", false: "on"} { // contact=true is closed
		if v, _ := contact.value(map[string]any{"contact": raw}, epoch); v.State != want {
			t.Errorf("contact=%v → %v, want %v", raw, v.State, want)
		}
	}
	right := fixtureCaps(t, "tuya-ts0012")[1]
	if v, _ := right.value(map[string]any{"state_left": "OFF", "state_right": "ON"}, epoch); v.State != "on" || len(v.Attributes) != 0 {
		t.Fatalf("right = %+v", v)
	}
}

func TestSensorAndEventValues(t *testing.T) {
	caps := fixtureCaps(t, "generic-climate-sensor")
	temp, voltage := caps[0], caps[4]
	v, ok := temp.value(map[string]any{"temperature": 21.4, "humidity": 48.0}, epoch)
	if !ok || v.State != 21.4 || !reflect.DeepEqual(v.Attributes, map[string]any{"unit": "°C", "state_class": "measurement"}) {
		t.Fatalf("temperature = %+v", v)
	}
	if v, _ := voltage.value(map[string]any{"voltage": 3005.0}, epoch); v.State != 3.005 || v.Attributes["unit"] != "V" {
		t.Fatalf("voltage = %+v", v)
	}
	if v, ok := temp.value(map[string]any{"temperature": nil}, epoch); !ok || v.State != nil {
		t.Fatalf("null temperature = %+v", v)
	}
	if energy := fixtureCaps(t, "generic-plug")[2]; energy.Attributes["state_class"] != "total_increasing" {
		t.Fatalf("energy = %+v", energy)
	}

	action := fixtureCaps(t, "tuya-ts0044")[2]
	if types := action.Attributes["event_types"].([]string); len(types) != 12 || types[0] != "1_single" {
		t.Fatalf("event types = %v", types)
	}
	v, ok = action.value(map[string]any{"action": "2_double", "battery": 100.0}, epoch)
	if !ok || v.State != "2027-04-02T19:00:00.000Z" || v.Attributes["event_type"] != "2_double" || v.Attributes["event_types"] == nil {
		t.Fatalf("action = %+v", v)
	}
	if action.Attributes["event_type"] != nil {
		t.Fatal("the static attributes were changed")
	}
	for _, raw := range []any{"", nil, 3.0} {
		if _, ok := action.value(map[string]any{"action": raw}, epoch); ok {
			t.Fatalf("action %v counted as an event", raw)
		}
	}

	// Units the contract can't take are not mapped.
	if _, ok := mapSensor(expose{Name: "temperature", Property: "temperature", Unit: "°F"}); ok {
		t.Fatal("°F mapped")
	}
	if c, ok := mapSensor(expose{Name: "energy", Property: "energy", Unit: "Wh"}); !ok || c.scale != 0.001 {
		t.Fatalf("Wh = %+v", c)
	}
	if _, ok := mapSensor(expose{Name: "soil_moisture", Property: "soil_moisture"}); ok {
		t.Fatal("an unknown sensor was mapped")
	}
}

func TestPayloads(t *testing.T) {
	light := fixtureCaps(t, "generic-light")[0]
	sw := fixtureCaps(t, "tuya-ts0012")[0]
	contact := fixtureCaps(t, "generic-contact")[0]
	onOff := fixtureCaps(t, "tuya-ts0011")[0]
	onOff.Domain = "light" // a light without brightness or colour

	cases := []struct {
		name string
		c    capMap
		cmd  string
		p    map[string]any
		want map[string]any
		err  error
	}{
		{"switch on", sw, "turn_on", nil, map[string]any{"state_left": "ON"}, nil},
		{"switch off", sw, "turn_off", nil, map[string]any{"state_left": "OFF"}, nil},
		{"switch toggle", sw, "toggle", nil, map[string]any{"state_left": "TOGGLE"}, nil},
		{"switch unknown", sw, "open", nil, nil, adapter.ErrNotSupported},
		{"binary sensor", contact, "turn_on", nil, nil, adapter.ErrNotSupported},
		{"sensor", fixtureCaps(t, "generic-climate-sensor")[0], "turn_on", nil, nil, adapter.ErrNotSupported},
		{"light dim", light, "turn_on", map[string]any{"brightness_pct": 50.0, "transition": 1.5},
			map[string]any{"state": "ON", "brightness": 127, "transition": 1.5}, nil},
		{"light zero", light, "turn_on", map[string]any{"brightness_pct": 0.0}, map[string]any{"state": "OFF"}, nil},
		{"light kelvin", light, "turn_on", map[string]any{"color_temp_kelvin": 4000.0}, map[string]any{"state": "ON", "color_temp": 250}, nil},
		{"light kelvin clamp", light, "turn_on", map[string]any{"color_temp_kelvin": 1000.0}, map[string]any{"state": "ON", "color_temp": 454}, nil},
		{"light off transition", light, "turn_off", map[string]any{"transition": 2.0}, map[string]any{"state": "OFF", "transition": 2.0}, nil},
		{"light rgb", light, "turn_on", map[string]any{"rgb": []any{1, 2, 3}}, nil, adapter.ErrNotSupported},
		{"onoff dim", onOff, "turn_on", map[string]any{"brightness_pct": 10.0}, nil, adapter.ErrNotSupported},
		{"onoff kelvin", onOff, "turn_on", map[string]any{"color_temp_kelvin": 3000.0}, nil, adapter.ErrNotSupported},
	}
	for _, c := range cases {
		got, err := c.c.payload(adapter.Command{Name: c.cmd, Params: c.p})
		if !errors.Is(err, c.err) || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, %v; want %v, %v", c.name, got, err, c.want, c.err)
		}
	}
}

func TestHelpers(t *testing.T) {
	if got := normalize("Left Top-1 "); got != "left_top_1" {
		t.Fatalf("normalize = %q", got)
	}
	if mapExposes(json.RawMessage(`nope`)) != nil {
		t.Fatal("bad exposes mapped")
	}
	if n, ok := number(json.Number("2.5")); !ok || n != 2.5 {
		t.Fatal("json.Number")
	}
	if n, ok := number(3); !ok || n != 3 {
		t.Fatal("int")
	}
	for in, want := range map[string]string{"Battery": "battery", "Mains (single phase)": "mains", "DC Source": "mains", "": "unknown"} {
		if got := powerSource(in); got != want {
			t.Errorf("powerSource(%q) = %q", in, got)
		}
	}
	for _, c := range []struct {
		bd   bridgeDevice
		want string
	}{
		{bridgeDevice{InterviewState: "PENDING"}, adapter.InterviewPending},
		{bridgeDevice{InterviewCompleted: true}, adapter.InterviewSuccessful},
		{bridgeDevice{Interviewing: true}, adapter.InterviewPending},
		{bridgeDevice{}, adapter.InterviewFailed},
	} {
		if got := interview(c.bd); got != c.want {
			t.Errorf("interview(%+v) = %q", c.bd, got)
		}
	}
	if firmware(map[string]any{"revision": 20240710.0}) != "20240710" || firmware(map[string]any{"version": "8.0.3"}) != "8.0.3" || firmware(nil) != "" {
		t.Fatal("firmware")
	}
}

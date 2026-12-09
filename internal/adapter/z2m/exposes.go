package z2m

import (
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

// binaryClasses are the binary exposes that become binary_sensor entities,
// with whether the entity is hidden by default (arch §5.4).
var binaryClasses = map[string]bool{
	"contact":     false,
	"occupancy":   false,
	"water_leak":  false,
	"smoke":       false,
	"vibration":   false,
	"tamper":      true,
	"battery_low": true,
}

// sensorClass is how a numeric expose becomes a sensor (entity-model §4.4).
type sensorClass struct {
	class, unit, stateClass string
	hidden                  bool
}

// sensorClasses maps numeric expose names to sensor classes (arch §5.4).
// Other numeric exposes aren't mapped; their raw values show on the device
// page.
var sensorClasses = map[string]sensorClass{
	"temperature":     {"temperature", "°C", "measurement", false},
	"humidity":        {"humidity", "%", "measurement", false},
	"illuminance":     {"illuminance", "lx", "measurement", false},
	"illuminance_lux": {"illuminance", "lx", "measurement", false},
	"pressure":        {"pressure", "hPa", "measurement", false},
	"power":           {"power", "W", "measurement", false},
	"energy":          {"energy", "kWh", "total_increasing", false},
	"voltage":         {"voltage", "V", "measurement", false},
	"current":         {"current", "A", "measurement", false},
	"battery":         {"battery", "%", "measurement", true},
	"co2":             {"co2", "ppm", "measurement", false},
	"pm25":            {"pm25", "µg/m³", "measurement", false},
	"linkquality":     {"signal_strength", "LQI", "measurement", true}, // labelled "Signal strength" (U-4)
}

// unitScale converts a Z2M unit into the contract's unit (entity-model §5).
var unitScale = map[[2]string]float64{
	{"mV", "V"}: 0.001, {"Wh", "kWh"}: 0.001, {"mA", "A"}: 0.001, {"kW", "W"}: 1000, {"Pa", "hPa"}: 0.01, {"kPa", "hPa"}: 10,
}

// expose is one entry of a Z2M definition's exposes list.
type expose struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Property    string   `json:"property"`
	Endpoint    string   `json:"endpoint"`
	Unit        string   `json:"unit"`
	Values      []string `json:"values"`
	Access      int      `json:"access"`
	ValueOn     any      `json:"value_on"`
	ValueOff    any      `json:"value_off"`
	ValueToggle any      `json:"value_toggle"`
	ValueMin    *float64 `json:"value_min"`
	ValueMax    *float64 `json:"value_max"`
	ValueStep   *float64 `json:"value_step"`
	Features    []expose `json:"features"`
}

// capMap is how one capability maps to Z2M properties.
type capMap struct {
	adapter.Capability

	state       string // property holding the on/off or binary value
	valueOn     any
	valueOff    any
	valueToggle any

	brightness    string  // light: brightness property, "" if not dimmable
	brightnessMax float64 // light: Z2M brightness range is 0–brightnessMax
	colorTemp     string  // light: color_temp property (mired), "" if not tunable
	miredMin      float64
	miredMax      float64

	color string // light: colour property (xy or hue/saturation), "" if white only

	scale float64 // sensor: Z2M value × scale = contract value

	position string // cover: position property, "" if it can't be positioned

	setpoint, localTemp, systemMode, runningState string // climate properties
	tempMin, tempMax, tempStep                    float64
	hvacModes                                     []string

	lockState string // lock: lock_state property, for jammed
}

// mapExposes turns a definition's exposes into capabilities (arch §5.4).
// Exposes it doesn't map are skipped.
func mapExposes(raw json.RawMessage) []capMap {
	var exposes []expose
	if len(raw) == 0 || json.Unmarshal(raw, &exposes) != nil {
		return nil
	}
	var out []capMap
	seen := map[string]bool{}
	add := func(c capMap) {
		if c.state == "" || seen[c.Key] {
			return
		}
		seen[c.Key] = true
		out = append(out, c)
	}
	for _, e := range exposes {
		switch e.Type {
		case "light", "switch":
			add(mapComposite(e))
		case "cover":
			add(mapCover(e))
		case "climate":
			add(mapClimate(e))
		case "lock":
			add(mapLock(e))
		case "binary":
			hidden, ok := binaryClasses[e.Name]
			if !ok || e.Property == "" {
				continue
			}
			key := normalize(e.Property)
			add(capMap{
				Capability: adapter.Capability{Key: key, Domain: "binary_sensor", DeviceClass: e.Name,
					Label: orDefault(e.Label, e.Name), Hidden: hidden},
				state: e.Property, valueOn: e.ValueOn, valueOff: e.ValueOff,
			})
		case "numeric":
			if c, ok := mapSensor(e); ok {
				add(c)
			}
		case "enum":
			if e.Name == "action" && e.Property != "" && len(e.Values) > 0 {
				add(capMap{
					Capability: adapter.Capability{Key: normalize(e.Property), Domain: "event", DeviceClass: "button",
						Label: "Button", Attributes: map[string]any{"event_types": e.Values}},
					state: e.Property,
				})
			}
		}
	}
	return out
}

func mapSensor(e expose) (capMap, bool) {
	sc, ok := sensorClasses[e.Name]
	if !ok || e.Property == "" {
		return capMap{}, false
	}
	scale := 1.0
	if e.Unit != "" && !strings.EqualFold(e.Unit, sc.unit) {
		scale, ok = unitScale[[2]string{e.Unit, sc.unit}]
		if !ok {
			return capMap{}, false // a unit we can't convert
		}
	}
	hidden := sc.hidden || e.Name == "voltage" && e.Unit == "mV" // a battery's voltage
	return capMap{
		Capability: adapter.Capability{Key: normalize(e.Property), Domain: "sensor", DeviceClass: sc.class,
			Label: sensorLabel(e, sc), Hidden: hidden,
			Attributes: map[string]any{"unit": sc.unit, "state_class": sc.stateClass}},
		state: e.Property, scale: scale,
	}, true
}

func mapComposite(e expose) capMap {
	c := capMap{Capability: adapter.Capability{Domain: e.Type, Key: e.Type}}
	if e.Endpoint != "" {
		c.Key = e.Type + "_" + normalize(e.Endpoint)
		c.Label = title(e.Endpoint)
	}
	for _, f := range e.Features {
		switch f.Name {
		case "state":
			c.state, c.valueOn, c.valueOff, c.valueToggle = f.Property, f.ValueOn, f.ValueOff, f.ValueToggle
		case "brightness":
			if e.Type == "light" {
				c.brightness, c.brightnessMax = f.Property, 254
				if f.ValueMax != nil && *f.ValueMax > 0 {
					c.brightnessMax = *f.ValueMax
				}
			}
		case "color_xy", "color_hs":
			if e.Type == "light" && f.Property != "" {
				c.color = f.Property
			}
		case "color_temp":
			if e.Type == "light" && f.ValueMin != nil && f.ValueMax != nil && *f.ValueMin > 0 && *f.ValueMax >= *f.ValueMin {
				c.colorTemp, c.miredMin, c.miredMax = f.Property, *f.ValueMin, *f.ValueMax
			}
		}
	}
	if c.valueOn == nil {
		c.valueOn, c.valueOff = "ON", "OFF"
	}
	if c.valueToggle == nil {
		c.valueToggle = "TOGGLE"
	}
	if e.Type == "light" {
		c.Attributes = map[string]any{"supported_color_modes": c.colorModes()}
		if c.colorTemp != "" {
			c.Attributes["min_color_temp_kelvin"] = kelvin(c.miredMax)
			c.Attributes["max_color_temp_kelvin"] = kelvin(c.miredMin)
		}
	}
	return c
}

func (c *capMap) colorModes() []string {
	var modes []string
	if c.colorTemp != "" {
		modes = append(modes, "color_temp")
	}
	if c.color != "" {
		modes = append(modes, "rgb")
	}
	switch {
	case len(modes) > 0:
		return modes
	case c.brightness != "":
		return []string{"brightness"}
	default:
		return []string{"onoff"}
	}
}

// present reports whether a payload mentions any of the capability's
// properties.
func (c *capMap) present(p map[string]any) bool {
	for _, prop := range []string{c.state, c.brightness, c.colorTemp, c.color, c.position, c.setpoint, c.localTemp, c.systemMode, c.runningState, c.lockState} {
		if _, ok := p[prop]; ok && prop != "" {
			return true
		}
	}
	return false
}

// value translates a Z2M state payload, received at now, into this
// capability's entity state. ok is false when the payload doesn't mention
// the capability.
func (c *capMap) value(p map[string]any, now time.Time) (adapter.Value, bool) {
	if !c.present(p) {
		return adapter.Value{}, false
	}
	raw := p[c.state]
	switch c.Domain {
	case "cover":
		return c.coverValue(p), true
	case "climate":
		return c.climateValue(p), true
	case "lock":
		return c.lockValue(p), true
	case "sensor":
		v := adapter.Value{Key: c.Key, Attributes: c.staticAttributes()}
		if n, ok := number(raw); ok {
			v.State = n
			if c.scale != 1 {
				v.State = math.Round(n*c.scale*1e6) / 1e6
			}
		}
		return v, true
	case "event":
		// An action is momentary: the state is when it happened.
		s, ok := raw.(string)
		if !ok || s == "" {
			return adapter.Value{}, false
		}
		v := adapter.Value{Key: c.Key, State: now.UTC().Format("2006-01-02T15:04:05.000Z"), Attributes: c.staticAttributes()}
		v.Attributes["event_type"] = s
		return v, true
	}
	v := adapter.Value{Key: c.Key, State: "off", Attributes: map[string]any{}}
	if equal(raw, c.valueOn) {
		v.State = "on"
	} else if !equal(raw, c.valueOff) {
		v.State = nil // a value Z2M didn't declare: unknown
	}
	if c.Domain != "light" {
		return v, true
	}
	v.Attributes = c.staticAttributes()
	mode := c.colorModes()[0]
	switch m, _ := p["color_mode"].(string); {
	case m == "color_temp" && c.colorTemp != "":
		mode = "color_temp"
	case (m == "xy" || m == "hs") && c.color != "":
		mode = "rgb"
	}
	if rgb, ok := colorRGB(p[c.color]); ok && c.color != "" {
		v.Attributes["rgb"] = rgb
	}
	if b, ok := number(p[c.brightness]); ok && c.brightness != "" {
		v.Attributes["brightness_pct"] = int(math.Round(b * 100 / c.brightnessMax))
	}
	if m, ok := number(p[c.colorTemp]); ok && c.colorTemp != "" && m > 0 {
		v.Attributes["color_temp_kelvin"] = kelvin(m)
	}
	v.Attributes["color_mode"] = mode
	return v, true
}

// staticAttributes returns a copy of the capability's fixed attributes.
func (c *capMap) staticAttributes() map[string]any {
	out := make(map[string]any, len(c.Attributes)+2)
	for k, a := range c.Attributes {
		out[k] = a
	}
	return out
}

// payload builds the Z2M /set payload for a domain command.
func (c *capMap) payload(cmd adapter.Command) (map[string]any, error) {
	switch c.Domain {
	case "cover":
		return c.coverPayload(cmd)
	case "climate":
		return c.climatePayload(cmd)
	case "lock":
		return c.lockPayload(cmd)
	case "light", "switch":
	default:
		return nil, adapter.ErrNotSupported
	}
	switch cmd.Name {
	case "turn_off":
		p := map[string]any{c.state: c.valueOff}
		if t, ok := number(cmd.Params["transition"]); ok && c.Domain == "light" {
			p["transition"] = t
		}
		return p, nil
	case "toggle":
		return map[string]any{c.state: c.valueToggle}, nil
	case "turn_on":
	default:
		return nil, adapter.ErrNotSupported
	}
	p := map[string]any{c.state: c.valueOn}
	if c.Domain != "light" {
		return p, nil
	}
	if raw, ok := cmd.Params["rgb"]; ok {
		rgb, ok := raw.([]any)
		if !ok || len(rgb) != 3 || c.color == "" {
			return nil, adapter.ErrNotSupported
		}
		col := map[string]any{}
		for i, k := range []string{"r", "g", "b"} {
			n, ok := number(rgb[i])
			if !ok {
				return nil, adapter.ErrNotSupported
			}
			col[k] = int(math.Round(math.Max(0, math.Min(255, n))))
		}
		p[c.color] = col
	}
	if pct, ok := number(cmd.Params["brightness_pct"]); ok {
		if c.brightness == "" {
			return nil, adapter.ErrNotSupported
		}
		if pct <= 0 {
			p[c.state] = c.valueOff
		} else {
			p[c.brightness] = int(math.Round(math.Min(pct, 100) * c.brightnessMax / 100))
		}
	}
	if k, ok := number(cmd.Params["color_temp_kelvin"]); ok {
		if c.colorTemp == "" || k <= 0 {
			return nil, adapter.ErrNotSupported
		}
		p[c.colorTemp] = int(math.Round(math.Max(c.miredMin, math.Min(c.miredMax, 1e6/k))))
	}
	if t, ok := number(cmd.Params["transition"]); ok {
		p["transition"] = t
	}
	return p, nil
}

func kelvin(mired float64) int {
	return int(math.Round(1e6 / mired))
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func equal(a, b any) bool {
	if x, ok := number(a); ok {
		y, ok := number(b)
		return ok && x == y
	}
	return a == b
}

// normalize turns a Z2M name into an object_id part (entity-model §1.2).
func normalize(s string) string {
	var b strings.Builder
	underscore := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			underscore = false
		} else if !underscore && b.Len() > 0 {
			b.WriteByte('_')
			underscore = true
		}
	}
	return strings.TrimSuffix(b.String(), "_")
}

func title(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

// sensorLabel names a sensor entity; Z2M's own label, except for the link
// quality, which the UI calls signal strength (U-4: no jargon).
func sensorLabel(e expose, sc sensorClass) string {
	if sc.class == "signal_strength" {
		return "Signal strength"
	}
	return orDefault(e.Label, title(strings.ReplaceAll(e.Name, "_", " ")))
}

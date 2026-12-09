package z2m

import (
	"encoding/json"
	"math"
	"strings"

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

// expose is one entry of a Z2M definition's exposes list.
type expose struct {
	Type        string   `json:"type"`
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Property    string   `json:"property"`
	Endpoint    string   `json:"endpoint"`
	Access      int      `json:"access"`
	ValueOn     any      `json:"value_on"`
	ValueOff    any      `json:"value_off"`
	ValueToggle any      `json:"value_toggle"`
	ValueMin    *float64 `json:"value_min"`
	ValueMax    *float64 `json:"value_max"`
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
}

// mapExposes turns a definition's exposes into capabilities (arch §5.4).
// Exposes that M1 doesn't map (sensors, actions, enums) are skipped.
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
		}
	}
	return out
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
	switch {
	case c.colorTemp != "":
		return []string{"color_temp"}
	case c.brightness != "":
		return []string{"brightness"}
	default:
		return []string{"onoff"}
	}
}

// value translates a Z2M state payload into this capability's entity
// state. ok is false when the payload doesn't mention the capability.
func (c *capMap) value(p map[string]any) (adapter.Value, bool) {
	raw, ok := p[c.state]
	if !ok {
		return adapter.Value{}, false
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
	for k, a := range c.Attributes {
		v.Attributes[k] = a
	}
	mode := c.colorModes()[0]
	if b, ok := number(p[c.brightness]); ok && c.brightness != "" {
		v.Attributes["brightness_pct"] = int(math.Round(b * 100 / c.brightnessMax))
	}
	if m, ok := number(p[c.colorTemp]); ok && c.colorTemp != "" && m > 0 {
		v.Attributes["color_temp_kelvin"] = kelvin(m)
	}
	v.Attributes["color_mode"] = mode
	return v, true
}

// payload builds the Z2M /set payload for a domain command.
func (c *capMap) payload(cmd adapter.Command) (map[string]any, error) {
	if c.Domain != "light" && c.Domain != "switch" {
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
	if _, ok := cmd.Params["rgb"]; ok {
		return nil, adapter.ErrNotSupported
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

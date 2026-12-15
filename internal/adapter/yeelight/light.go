package yeelight

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

// light is one light of a device: the main light, or the ambient
// ("background") light of a ceiling light, whose methods and properties
// start with "bg_".
type light struct {
	key    string // capability key: "light" or "ambient"
	prefix string // "" or "bg_"
}

var (
	mainLight    = light{key: "light"}
	ambientLight = light{key: "ambient", prefix: "bg_"}
)

// Colour temperature range of the Yeelight LAN protocol (set_ct_abx).
const (
	minKelvin = 1700
	maxKelvin = 6500
)

// ceilingKelvin: the white LEDs of Yeelight ceiling lights start at 2700 K.
var ceilingPrefixes = []string{"ceil", "ceiling"}

// lights returns the lights of a device from its supported methods.
func lights(support []string) []light {
	out := []light{}
	if slices.Contains(support, "set_power") {
		out = append(out, mainLight)
	}
	if slices.Contains(support, "bg_set_power") {
		out = append(out, ambientLight)
	}
	return out
}

func (l light) supports(support []string, method string) bool {
	return slices.Contains(support, l.prefix+method)
}

// colorModes are the entity-model colour modes the light supports.
func (l light) colorModes(support []string) []string {
	var modes []string
	if l.supports(support, "set_ct_abx") {
		modes = append(modes, "color_temp")
	}
	if l.supports(support, "set_rgb") || l.supports(support, "set_hsv") {
		modes = append(modes, "rgb")
	}
	switch {
	case len(modes) > 0:
		return modes
	case l.supports(support, "set_bright"):
		return []string{"brightness"}
	}
	return []string{"onoff"}
}

// capability is the light's entity description.
func (l light) capability(model string, support []string) adapter.Capability {
	modes := l.colorModes(support)
	c := adapter.Capability{Key: l.key, Domain: "light", Attributes: map[string]any{"supported_color_modes": modes}}
	if l == ambientLight {
		c.Label = "Ambient"
	}
	if slices.Contains(modes, "color_temp") {
		lo := minKelvin
		if l == mainLight && isCeiling(model) {
			lo = 2700
		}
		c.Attributes["min_color_temp_kelvin"], c.Attributes["max_color_temp_kelvin"] = lo, maxKelvin
	}
	return c
}

func isCeiling(model string) bool {
	for _, p := range ceilingPrefixes {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

// props are the properties get_prop asks for, for every light of a device.
func props(ls []light) []string {
	var out []string
	for _, l := range ls {
		for _, p := range []string{"power", "bright", "ct", "rgb", "hue", "sat"} {
			out = append(out, l.prefix+p)
		}
		if l == mainLight {
			out = append(out, "color_mode", "active_mode", "nl_br")
		} else {
			out = append(out, "bg_lmode")
		}
	}
	return out
}

// value is the light's entity state from the device's properties.
func (l light) value(p map[string]string, c adapter.Capability) adapter.Value {
	v := adapter.Value{Key: l.key, Attributes: map[string]any{}}
	for k, a := range c.Attributes {
		v.Attributes[k] = a
	}
	switch p[l.prefix+"power"] {
	case "on":
		v.State = "on"
	case "off":
		v.State = "off"
	}
	modes := stringList(c.Attributes["supported_color_modes"])
	if len(modes) == 0 || slices.Equal(modes, []string{"onoff"}) {
		v.Attributes["color_mode"] = "onoff"
		return v
	}
	bright := p[l.prefix+"bright"]
	if l == mainLight && p["active_mode"] == "1" && p["nl_br"] != "" && p["nl_br"] != "0" {
		bright = p["nl_br"] // moonlight mode
	}
	if b, err := strconv.Atoi(bright); err == nil {
		v.Attributes["brightness_pct"] = min(max(b, 0), 100)
	}
	modeProp := "color_mode"
	if l == ambientLight {
		modeProp = "bg_lmode"
	}
	mode := modes[0]
	switch p[modeProp] {
	case "1", "3":
		if slices.Contains(modes, "rgb") {
			mode = "rgb"
		}
	case "2":
		if slices.Contains(modes, "color_temp") {
			mode = "color_temp"
		}
	}
	v.Attributes["color_mode"] = mode
	if slices.Contains(modes, "color_temp") {
		if k, err := strconv.Atoi(p[l.prefix+"ct"]); err == nil && k > 0 {
			v.Attributes["color_temp_kelvin"] = k
		}
	}
	if slices.Contains(modes, "rgb") {
		if p[modeProp] == "3" {
			h, errH := strconv.Atoi(p[l.prefix+"hue"])
			s, errS := strconv.Atoi(p[l.prefix+"sat"])
			if errH == nil && errS == nil {
				v.Attributes["rgb"] = hsvRGB(float64(h), float64(s)/100)
			}
		} else if n, err := strconv.Atoi(p[l.prefix+"rgb"]); err == nil && n >= 0 {
			v.Attributes["rgb"] = []int{n >> 16 & 0xff, n >> 8 & 0xff, n & 0xff}
		}
	}
	return v
}

// hsvRGB converts a hue (0–359) and saturation (0–1) at full value to RGB.
func hsvRGB(h, s float64) []int {
	c := s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := 1 - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g = c, x
	case h < 120:
		r, g = x, c
	case h < 180:
		g, b = c, x
	case h < 240:
		g, b = x, c
	case h < 300:
		r, b = x, c
	default:
		r, b = c, x
	}
	f := func(v float64) int { return int(math.Round((v + m) * 255)) }
	return []int{f(r), f(g), f(b)}
}

// call is one LAN-protocol request.
type call struct {
	method string
	params []any
}

// plan turns a domain command into the requests for this light. on is the
// light's current power. Values are set only once the light is on: devices
// refuse them while off.
func (l light) plan(cmd adapter.Command, support []string, on bool) ([]call, error) {
	effect := []any{"sudden", 0}
	if t, ok := number(cmd.Params["transition"]); ok && t > 0 {
		effect = []any{"smooth", max(30, int(math.Round(t*1000)))}
	}
	with := func(method string, args ...any) call {
		return call{method: l.prefix + method, params: append(args, effect...)}
	}
	need := func(methods ...string) error {
		for _, m := range methods {
			if !l.supports(support, m) {
				return adapter.ErrNotSupported
			}
		}
		return nil
	}
	switch cmd.Name {
	case "turn_off":
		return []call{with("set_power", "off")}, need("set_power")
	case "toggle":
		return []call{{method: l.prefix + "toggle", params: []any{}}}, need("toggle")
	case "turn_on":
	default:
		return nil, adapter.ErrNotSupported
	}
	if b, ok := number(cmd.Params["brightness_pct"]); ok && b <= 0 {
		return []call{with("set_power", "off")}, need("set_power")
	}
	var calls []call
	if !on {
		calls = append(calls, with("set_power", "on"))
	}
	if k, ok := number(cmd.Params["color_temp_kelvin"]); ok {
		if err := need("set_ct_abx"); err != nil {
			return nil, err
		}
		calls = append(calls, with("set_ct_abx", int(math.Round(min(max(k, minKelvin), maxKelvin)))))
	}
	if raw, ok := cmd.Params["rgb"]; ok {
		rgb, ok := rgbOf(raw)
		if !ok || need("set_rgb") != nil {
			return nil, adapter.ErrNotSupported
		}
		calls = append(calls, with("set_rgb", rgb[0]<<16|rgb[1]<<8|rgb[2]))
	}
	if b, ok := number(cmd.Params["brightness_pct"]); ok {
		if err := need("set_bright"); err != nil {
			return nil, err
		}
		calls = append(calls, with("set_bright", int(math.Round(min(max(b, 1), 100)))))
	}
	if len(calls) == 0 { // already on, nothing to change
		calls = append(calls, with("set_power", "on"))
	}
	return calls, need("set_power")
}

// rgbOf reads [r, g, b] as decoded from JSON or built in Go.
func rgbOf(v any) ([3]int, bool) {
	var parts []any
	switch t := v.(type) {
	case []any:
		parts = t
	case []int:
		for _, n := range t {
			parts = append(parts, n)
		}
	case []float64:
		for _, n := range t {
			parts = append(parts, n)
		}
	}
	var out [3]int
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, ok := number(p)
		if !ok {
			return out, false
		}
		out[i] = int(math.Round(min(max(n, 0), 255)))
	}
	return out, true
}

func number(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	}
	return 0, false
}

// stringList reads a list of strings, also as decoded from JSON.
func stringList(v any) []string {
	switch t := v.(type) {
	case []string:
		return t
	case []any:
		out := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

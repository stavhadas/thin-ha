package sensibo

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

// Capability keys of a pod.
const (
	keyClimate     = "climate"
	keyTemperature = "temperature"
	keyHumidity    = "humidity"
	keyDisplay     = "display"
)

// modeOrder is the order of the hub's climate modes (entity-model §4.7)
// and Sensibo's name for each.
var modeOrder = []struct{ hub, sensibo string }{
	{"heat", "heat"}, {"cool", "cool"}, {"auto", "auto"}, {"dry", "dry"}, {"fan_only", "fan"},
}

func hubMode(m string) string {
	for _, x := range modeOrder {
		if x.sensibo == m {
			return x.hub
		}
	}
	return ""
}

func sensiboMode(m string) string {
	for _, x := range modeOrder {
		if x.hub == m {
			return x.sensibo
		}
	}
	return ""
}

// snake turns Sensibo's camelCase names ("fixedTop") into the hub's
// ("fixed_top").
func snake(s string) string {
	var b strings.Builder
	for i, r := range s {
		if unicode.IsUpper(r) {
			if i > 0 {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}

func snakes(l []string) []string {
	out := make([]string, len(l))
	for i, s := range l {
		out[i] = snake(s)
	}
	return out
}

// fromSnake finds the Sensibo name in l whose snake form is s.
func fromSnake(l []string, s string) (string, bool) {
	for _, x := range l {
		if snake(x) == s {
			return x, true
		}
	}
	return "", false
}

// union collects each mode's list in mode order, without repeats.
func union(p pod, f func(modeCaps) []string) []string {
	var out []string
	for _, m := range modeOrder {
		c, ok := p.Remote.Modes[m.sensibo]
		if !ok {
			continue
		}
		for _, v := range f(c) {
			if !slices.Contains(out, v) {
				out = append(out, v)
			}
		}
	}
	return out
}

func hasDisplay(p pod) bool {
	l := union(p, func(c modeCaps) []string { return c.Light })
	return slices.Contains(l, "on") && slices.Contains(l, "off")
}

// capabilities maps a pod to the hub's entities: the AC, its readings and,
// when the remote has one, the display light.
func capabilities(p pod) []adapter.Capability {
	modes := []string{"off"}
	lo, hi := math.Inf(1), math.Inf(-1)
	for _, m := range modeOrder {
		c, ok := p.Remote.Modes[m.sensibo]
		if !ok {
			continue
		}
		modes = append(modes, m.hub)
		for _, t := range c.celsius() {
			lo, hi = math.Min(lo, t), math.Max(hi, t)
		}
	}
	if math.IsInf(lo, 1) {
		lo, hi = 16, 30
	}
	attrs := map[string]any{"hvac_modes": modes, "min_temp": lo, "max_temp": hi, "temp_step": 1.0}
	if l := union(p, func(c modeCaps) []string { return c.FanLevels }); len(l) > 0 {
		attrs["fan_modes"] = snakes(l)
	}
	if l := union(p, func(c modeCaps) []string { return c.Swing }); len(l) > 0 {
		attrs["swing_modes"] = snakes(l)
	}
	if l := union(p, func(c modeCaps) []string { return c.HorizontalSwing }); len(l) > 0 {
		attrs["swing_horizontal_modes"] = snakes(l)
	}
	caps := []adapter.Capability{
		{Key: keyClimate, Domain: "climate", Attributes: attrs},
		{Key: keyTemperature, Domain: "sensor", DeviceClass: "temperature", Label: "Temperature",
			Attributes: map[string]any{"unit": "°C", "state_class": "measurement"}},
		{Key: keyHumidity, Domain: "sensor", DeviceClass: "humidity", Label: "Humidity",
			Attributes: map[string]any{"unit": "%", "state_class": "measurement"}},
	}
	if hasDisplay(p) {
		caps = append(caps, adapter.Capability{Key: keyDisplay, Domain: "switch", Label: "Display"})
	}
	return caps
}

// values maps a pod's reported state to the values of its entities. Each
// carries its capability's static attributes too: a report replaces an
// entity's attributes as a whole.
func values(p pod) []adapter.Value {
	out := reported(p)
	static := map[string]map[string]any{}
	for _, c := range capabilities(p) {
		static[c.Key] = c.Attributes
	}
	for i, v := range out {
		if len(static[v.Key]) == 0 {
			continue
		}
		attrs := map[string]any{}
		for k, x := range static[v.Key] {
			attrs[k] = x
		}
		for k, x := range v.Attributes {
			attrs[k] = x
		}
		out[i].Attributes = attrs
	}
	return out
}

// reported is the changing part of a pod's values.
func reported(p pod) []adapter.Value {
	st := p.ACState
	mode := "off"
	if st.on() {
		if m := hubMode(st.str("mode")); m != "" {
			mode = m
		}
	}
	attrs := map[string]any{"current_temperature": nil, "target_temperature": nil}
	if t := p.Measurements.Temperature; t != nil {
		attrs["current_temperature"] = *t
	}
	if t, ok := st.target(); ok && len(p.Remote.Modes[st.str("mode")].celsius()) > 0 {
		attrs["target_temperature"] = t
	}
	for k, attr := range map[string]string{"fanLevel": "fan_mode", "swing": "swing_mode", "horizontalSwing": "swing_horizontal_mode"} {
		if v := st.str(k); v != "" {
			attrs[attr] = snake(v)
		}
	}
	out := []adapter.Value{{Key: keyClimate, State: mode, Attributes: attrs}}
	reading := func(key string, v *float64) {
		var s any
		if v != nil {
			s = *v
		}
		out = append(out, adapter.Value{Key: key, State: s})
	}
	reading(keyTemperature, p.Measurements.Temperature)
	reading(keyHumidity, p.Measurements.Humidity)
	if hasDisplay(p) {
		out = append(out, adapter.Value{Key: keyDisplay, State: st.str("light")})
	}
	return out
}

// plan applies one command to the AC state and returns the state to send.
func plan(p pod, st acState, cmd adapter.Command) (acState, error) {
	st = st.clone()
	caps := func() (modeCaps, error) {
		c, ok := p.Remote.Modes[st.str("mode")]
		if !ok {
			return c, fmt.Errorf("%w: the AC reports no mode", adapter.ErrNotSupported)
		}
		return c, nil
	}
	str := func(k string) string { s, _ := cmd.Params[k].(string); return s }
	pick := func(list []string, param, field, what string) error {
		v, ok := fromSnake(list, str(param))
		if !ok {
			return fmt.Errorf("%w: %s %q is not offered in %s mode", adapter.ErrNotSupported, what, str(param), hubMode(st.str("mode")))
		}
		st[field] = v
		return nil
	}
	switch cmd.Key + "/" + cmd.Name {
	case keyClimate + "/set_mode":
		m := str("mode")
		if m == "off" {
			st["on"] = false
			return st, nil
		}
		sm := sensiboMode(m)
		if _, ok := p.Remote.Modes[sm]; !ok {
			return nil, fmt.Errorf("%w: the AC has no %s mode", adapter.ErrNotSupported, m)
		}
		st["on"], st["mode"] = true, sm
		fit(p, st)
	case keyClimate + "/set_temperature":
		c, err := caps()
		if err != nil {
			return nil, err
		}
		vals := c.celsius()
		if len(vals) == 0 {
			return nil, fmt.Errorf("%w: %s mode has no target temperature", adapter.ErrNotSupported, hubMode(st.str("mode")))
		}
		t, _ := cmd.Params["temperature"].(float64)
		st["targetTemperature"], st["temperatureUnit"] = nearest(vals, t), "C"
	case keyClimate + "/set_fan_mode":
		c, err := caps()
		if err != nil {
			return nil, err
		}
		return st, pick(c.FanLevels, "fan_mode", "fanLevel", "fan speed")
	case keyClimate + "/set_swing_mode":
		c, err := caps()
		if err != nil {
			return nil, err
		}
		return st, pick(c.Swing, "swing_mode", "swing", "swing")
	case keyClimate + "/set_swing_horizontal_mode":
		c, err := caps()
		if err != nil {
			return nil, err
		}
		return st, pick(c.HorizontalSwing, "swing_horizontal_mode", "horizontalSwing", "horizontal swing")
	case keyDisplay + "/turn_on":
		st["light"] = "on"
	case keyDisplay + "/turn_off":
		st["light"] = "off"
	case keyDisplay + "/toggle":
		st["light"] = map[bool]string{true: "off", false: "on"}[st.str("light") == "on"]
	default:
		return nil, fmt.Errorf("%w: %s on %s", adapter.ErrNotSupported, cmd.Name, cmd.Key)
	}
	return st, nil
}

// fit makes the target temperature, fan speed and swing valid for the
// state's mode, which a mode change can break.
func fit(p pod, st acState) {
	c := p.Remote.Modes[st.str("mode")]
	unit := st.str("temperatureUnit")
	if unit == "" {
		unit = "C"
	}
	if vals := c.Temperatures[unit].Values; len(vals) > 0 {
		t, ok := st["targetTemperature"].(float64)
		if !ok {
			t = vals[len(vals)/2]
		}
		st["targetTemperature"], st["temperatureUnit"] = nearest(vals, t), unit
	}
	keep := func(field string, list []string, prefer string) {
		if len(list) == 0 || slices.Contains(list, st.str(field)) {
			return
		}
		if slices.Contains(list, prefer) {
			st[field] = prefer
		} else {
			st[field] = list[0]
		}
	}
	keep("fanLevel", c.FanLevels, "auto")
	keep("swing", c.Swing, "stopped")
	keep("horizontalSwing", c.HorizontalSwing, "stopped")
}

// nearest returns the value of vals closest to t; ties go to the lower.
func nearest(vals []float64, t float64) float64 {
	best := vals[0]
	for _, v := range vals[1:] {
		if math.Abs(v-t) < math.Abs(best-t) {
			best = v
		}
	}
	return best
}

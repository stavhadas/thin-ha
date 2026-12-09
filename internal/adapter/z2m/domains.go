package z2m

import (
	"math"
	"slices"
	"strings"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

// The composite exposes beyond light and switch (arch §5.4, entity-model
// §4.6–§4.8): cover, climate and lock.

// hvacModes are the climate modes of the contract (entity-model §4.7).
var hvacModes = []string{"off", "heat", "cool", "auto"}

func mapCover(e expose) capMap {
	c := capMap{Capability: compositeCapability(e)}
	for _, f := range e.Features {
		switch f.Name {
		case "state":
			c.state = f.Property
		case "position":
			c.position = f.Property
		}
	}
	c.Attributes = map[string]any{"supports_position": c.position != ""}
	return c
}

func mapClimate(e expose) capMap {
	c := capMap{Capability: compositeCapability(e), tempMin: 5, tempMax: 35, tempStep: 0.5}
	var setpoints = map[string]expose{}
	for _, f := range e.Features {
		switch f.Name {
		case "occupied_heating_setpoint", "current_heating_setpoint", "occupied_cooling_setpoint":
			setpoints[f.Name] = f
		case "local_temperature":
			c.localTemp = f.Property
		case "system_mode":
			c.systemMode = f.Property
			for _, m := range f.Values {
				if slices.Contains(hvacModes, m) {
					c.hvacModes = append(c.hvacModes, m)
				}
			}
		case "running_state":
			c.runningState = f.Property
		}
	}
	for _, name := range []string{"occupied_heating_setpoint", "current_heating_setpoint", "occupied_cooling_setpoint"} {
		if f, ok := setpoints[name]; ok {
			c.setpoint = f.Property
			if f.ValueMin != nil {
				c.tempMin = *f.ValueMin
			}
			if f.ValueMax != nil {
				c.tempMax = *f.ValueMax
			}
			if f.ValueStep != nil && *f.ValueStep > 0 {
				c.tempStep = *f.ValueStep
			}
			break
		}
	}
	if len(c.hvacModes) == 0 {
		c.hvacModes = []string{"heat"} // a thermostat without modes only heats
	}
	// The state comes from system_mode; without it, the setpoint marks the
	// capability as present.
	c.state = orDefault(c.systemMode, c.setpoint)
	c.Attributes = map[string]any{"hvac_modes": c.hvacModes, "min_temp": c.tempMin, "max_temp": c.tempMax, "temp_step": c.tempStep}
	return c
}

func mapLock(e expose) capMap {
	c := capMap{Capability: compositeCapability(e)}
	for _, f := range e.Features {
		switch f.Name {
		case "state":
			c.state, c.valueOn, c.valueOff = f.Property, orAny(f.ValueOn, "LOCK"), orAny(f.ValueOff, "UNLOCK")
		case "lock_state":
			c.lockState = f.Property
		}
	}
	return c
}

func compositeCapability(e expose) adapter.Capability {
	c := adapter.Capability{Domain: e.Type, Key: e.Type}
	if e.Endpoint != "" {
		c.Key = e.Type + "_" + normalize(e.Endpoint)
		c.Label = title(e.Endpoint)
	}
	return c
}

func (c *capMap) coverValue(p map[string]any) adapter.Value {
	v := adapter.Value{Key: c.Key, Attributes: c.staticAttributes()}
	pos, hasPos := number(p[c.position])
	if hasPos && c.position != "" {
		v.Attributes["position"] = int(math.Round(pos))
	}
	switch s, _ := p[c.state].(string); strings.ToUpper(s) {
	case "OPEN":
		v.State = "open"
	case "CLOSE", "CLOSED":
		v.State = "closed"
	default:
		if hasPos && c.position != "" {
			v.State = map[bool]string{true: "open", false: "closed"}[pos > 0]
		}
	}
	switch m, _ := p["moving"].(string); strings.ToUpper(m) {
	case "UP":
		v.State = "opening"
	case "DOWN":
		v.State = "closing"
	}
	return v
}

func (c *capMap) climateValue(p map[string]any) adapter.Value {
	v := adapter.Value{Key: c.Key, Attributes: c.staticAttributes()}
	if c.systemMode == "" {
		v.State = "heat"
	} else if m, ok := p[c.systemMode].(string); ok && slices.Contains(hvacModes, m) {
		v.State = m
	}
	if t, ok := number(p[c.localTemp]); ok && c.localTemp != "" {
		v.Attributes["current_temperature"] = t
	}
	if t, ok := number(p[c.setpoint]); ok && c.setpoint != "" {
		v.Attributes["target_temperature"] = t
	}
	action := "idle"
	if c.runningState != "" {
		switch r, _ := p[c.runningState].(string); r {
		case "heat":
			action = "heating"
		case "cool":
			action = "cooling"
		}
	}
	if v.State == "off" {
		action = "off"
	}
	v.Attributes["hvac_action"] = action
	return v
}

func (c *capMap) lockValue(p map[string]any) adapter.Value {
	v := adapter.Value{Key: c.Key, Attributes: map[string]any{}}
	switch raw := p[c.state]; {
	case equal(raw, c.valueOn):
		v.State = "locked"
	case equal(raw, c.valueOff):
		v.State = "unlocked"
	}
	if s, _ := p[c.lockState].(string); c.lockState != "" && s == "not_fully_locked" {
		v.State = "jammed"
	}
	return v
}

func (c *capMap) coverPayload(cmd adapter.Command) (map[string]any, error) {
	switch cmd.Name {
	case "open", "close", "stop":
		if c.state == "" {
			return nil, adapter.ErrNotSupported
		}
		return map[string]any{c.state: map[string]string{"open": "OPEN", "close": "CLOSE", "stop": "STOP"}[cmd.Name]}, nil
	case "set_position":
		pos, ok := number(cmd.Params["position"])
		if !ok || c.position == "" {
			return nil, adapter.ErrNotSupported
		}
		return map[string]any{c.position: int(math.Round(math.Max(0, math.Min(100, pos))))}, nil
	}
	return nil, adapter.ErrNotSupported
}

func (c *capMap) climatePayload(cmd adapter.Command) (map[string]any, error) {
	switch cmd.Name {
	case "set_temperature":
		t, ok := number(cmd.Params["temperature"])
		if !ok || c.setpoint == "" {
			return nil, adapter.ErrNotSupported
		}
		t = math.Round(math.Max(c.tempMin, math.Min(c.tempMax, t))/c.tempStep) * c.tempStep
		return map[string]any{c.setpoint: math.Round(t*100) / 100}, nil
	case "set_mode":
		m, _ := cmd.Params["mode"].(string)
		if c.systemMode == "" || !slices.Contains(c.hvacModes, m) {
			return nil, adapter.ErrNotSupported
		}
		return map[string]any{c.systemMode: m}, nil
	}
	return nil, adapter.ErrNotSupported
}

func (c *capMap) lockPayload(cmd adapter.Command) (map[string]any, error) {
	switch cmd.Name {
	case "lock":
		return map[string]any{c.state: c.valueOn}, nil
	case "unlock":
		return map[string]any{c.state: c.valueOff}, nil
	}
	return nil, adapter.ErrNotSupported
}

// xyToRGB converts CIE xy at full brightness to sRGB (the conversion Hue
// documents for its lights).
func xyToRGB(x, y float64) []int {
	if y <= 0 {
		return []int{255, 255, 255}
	}
	X, Y, Z := x/y, 1.0, (1-x-y)/y
	r := X*1.656492 - Y*0.354851 - Z*0.255038
	g := -X*0.707196 + Y*1.655397 + Z*0.036152
	b := X*0.051713 - Y*0.121364 + Z*1.011530
	m := math.Max(r, math.Max(g, b))
	out := make([]int, 3)
	for i, v := range []float64{r, g, b} {
		if m > 1 {
			v /= m
		}
		v = math.Max(0, v)
		if v <= 0.0031308 {
			v *= 12.92
		} else {
			v = 1.055*math.Pow(v, 1/2.4) - 0.055
		}
		out[i] = int(math.Round(math.Min(1, v) * 255))
	}
	return out
}

// hsToRGB converts hue (degrees) and saturation (%) at full value to RGB.
func hsToRGB(h, s float64) []int {
	h, s = math.Mod(math.Mod(h, 360)+360, 360)/60, math.Max(0, math.Min(100, s))/100
	c := s
	x := c * (1 - math.Abs(math.Mod(h, 2)-1))
	var r, g, b float64
	switch int(h) {
	case 0:
		r, g = c, x
	case 1:
		r, g = x, c
	case 2:
		g, b = c, x
	case 3:
		g, b = x, c
	case 4:
		r, b = x, c
	default:
		r, b = c, x
	}
	m := 1 - c
	return []int{int(math.Round((r + m) * 255)), int(math.Round((g + m) * 255)), int(math.Round((b + m) * 255))}
}

// colorRGB reads a Z2M colour object (xy, hue/saturation or r/g/b) as RGB.
func colorRGB(raw any) ([]int, bool) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false
	}
	if r, ok := number(m["r"]); ok {
		g, _ := number(m["g"])
		b, _ := number(m["b"])
		return []int{int(r), int(g), int(b)}, true
	}
	if x, ok := number(m["x"]); ok {
		y, _ := number(m["y"])
		return xyToRGB(x, y), true
	}
	if h, ok := number(m["hue"]); ok {
		s, _ := number(m["saturation"])
		return hsToRGB(h, s), true
	}
	return nil, false
}

func orAny(v, def any) any {
	if v == nil {
		return def
	}
	return v
}

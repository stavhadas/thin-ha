package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/state"
)

// Accepted is the result of a command (api/openapi.yaml CommandAccepted).
type Accepted struct {
	At    time.Time
	Notes []string // e.g. a clamped value
}

// Command validates a domain command and sends it to the entity's device
// (entity-model §4, §4.11). It returns once the command is sent.
func (s *Service) Command(ctx context.Context, entityID, name string, params map[string]any) (Accepted, error) {
	e, ok := s.reg.Entity(entityID)
	if !ok {
		return Accepted{}, errorf(CodeEntityNotFound, "%s does not exist", entityID)
	}
	if params == nil {
		params = map[string]any{}
	}
	attrs := capabilities(e.Capabilities)
	params, notes, err := validate(e.Domain, name, params, attrs)
	if err != nil {
		return Accepted{}, err
	}
	if e.DeviceID == "" {
		if err := s.helperCommand(ctx, entityID, name, params); err != nil {
			return Accepted{}, err
		}
		s.publishCommand(ctx, entityID, name, params)
		return Accepted{At: s.clk.Now(), Notes: notes}, nil
	}
	d, _ := s.reg.Device(e.DeviceID)
	ad := s.adapterNamed(d.Adapter)
	if st, _ := s.states.Get(entityID); !st.Available || ad == nil {
		if !s.adapterReady(d.Adapter) {
			return Accepted{}, notReady(d.Adapter, nil)
		}
		return Accepted{}, errorf(CodeEntityUnavailable, "%s is unavailable", entityID)
	}
	err = ad.Command(ctx, adapter.Command{DeviceID: e.DeviceID, Key: e.Property, Name: name, Params: params})
	switch {
	case err == nil:
		s.publishCommand(ctx, entityID, name, params)
		return Accepted{At: s.clk.Now(), Notes: notes}, nil
	case errors.Is(err, adapter.ErrNotSupported):
		return Accepted{}, &Error{Code: CodeNotSupported, Detail: fmt.Sprintf("%s can't do %s with these params", entityID, name), Err: err}
	case errors.Is(err, adapter.ErrUnknownDevice):
		return Accepted{}, &Error{Code: CodeEntityUnavailable, Detail: entityID + " is not on the network", Err: err}
	case errors.Is(err, adapter.ErrUnavailable), errors.Is(err, adapter.ErrTimeout):
		return Accepted{}, notReady(d.Adapter, err)
	}
	return Accepted{}, &Error{Code: CodeInternal, Detail: "command failed", Err: err}
}

// publishCommand records a sent command for the logbook.
func (s *Service) publishCommand(ctx context.Context, entityID, name string, params map[string]any) {
	src := SourceOf(ctx)
	s.states.Publish(state.Event{Type: EventCommand, EntityID: entityID,
		Data: map[string]any{"command": name, "params": params, "source": map[string]any{"kind": src.Kind, "id": src.ID}}})
}

// validate checks a command against its domain (schemas/command.v1.json)
// and the entity's capabilities. It returns the params to send, with
// numbers normalized and out-of-range values clamped, and notes.
func validate(domain, name string, params, attrs map[string]any) (map[string]any, []string, error) {
	var allowed map[string]bool
	switch domain {
	case "switch", "toggle":
		if !slices.Contains([]string{"turn_on", "turn_off", "toggle"}, name) {
			return nil, nil, invalid("/command", "enum", "%s is not a command of %s", name, domain)
		}
		allowed = map[string]bool{}
	case "light":
		switch name {
		case "turn_on":
			allowed = map[string]bool{"brightness_pct": true, "color_temp_kelvin": true, "rgb": true, "transition": true}
		case "turn_off":
			allowed = map[string]bool{"transition": true}
		case "toggle":
			allowed = map[string]bool{}
		default:
			return nil, nil, invalid("/command", "enum", "%s is not a command of %s", name, domain)
		}
	case "timer":
		return validateTimer(name, params)
	case "cover", "climate", "lock":
		return validateOther(domain, name, params, attrs)
	default:
		return nil, nil, invalid("/command", "enum", "%s entities take no commands", domain)
	}
	for k := range params {
		if !allowed[k] {
			return nil, nil, invalid("/params/"+k, "additional_property", "%s is not a parameter of %s", k, name)
		}
	}
	out := map[string]any{}
	var notes []string
	if v, ok := params["transition"]; ok {
		t, ok := num(v)
		if !ok || t < 0 || t > 300 {
			return nil, nil, invalid("/params/transition", "maximum", "transition must be a number from 0 to 300")
		}
		out["transition"] = t
	}
	if v, ok := params["brightness_pct"]; ok {
		b, ok := integer(v)
		if !ok || b < 0 || b > 100 {
			return nil, nil, invalid("/params/brightness_pct", "maximum", "brightness_pct must be an integer from 0 to 100")
		}
		if attrs != nil && modes(attrs, "onoff") {
			return nil, nil, errorf(CodeNotSupported, "this light can't be dimmed")
		}
		out["brightness_pct"] = b
	}
	if _, ok := params["rgb"]; ok {
		if _, ct := params["color_temp_kelvin"]; ct {
			return nil, nil, invalid("/params", "not", "rgb and color_temp_kelvin can't be used together")
		}
		if err := checkRGB(params["rgb"]); err != nil {
			return nil, nil, err
		}
		if attrs != nil && !modes(attrs, "rgb") {
			return nil, nil, errorf(CodeNotSupported, "this light has no colour")
		}
		out["rgb"] = params["rgb"]
	}
	if v, ok := params["color_temp_kelvin"]; ok {
		k, ok := integer(v)
		if !ok || k < 1000 || k > 10000 {
			return nil, nil, invalid("/params/color_temp_kelvin", "maximum", "color_temp_kelvin must be an integer from 1000 to 10000")
		}
		if attrs != nil && !modes(attrs, "color_temp") {
			return nil, nil, errorf(CodeNotSupported, "this light has no colour temperature")
		}
		lo, hi := intAttr(attrs, "min_color_temp_kelvin", 1000), intAttr(attrs, "max_color_temp_kelvin", 10000)
		if c := min(max(k, lo), hi); c != k {
			notes = append(notes, fmt.Sprintf("color_temp_kelvin clamped to %d", c))
			k = c
		}
		out["color_temp_kelvin"] = k
	}
	return out, notes, nil
}

// commands lists each domain's commands and their parameters
// (schemas/command.v1.json).
var commands = map[string]map[string][]string{
	"cover": {"open": nil, "close": nil, "stop": nil, "set_position": {"position"}},
	"climate": {"set_temperature": {"temperature"}, "set_mode": {"mode"}, "set_fan_mode": {"fan_mode"},
		"set_swing_mode": {"swing_mode"}, "set_swing_horizontal_mode": {"swing_horizontal_mode"}},
	"lock": {"lock": nil, "unlock": nil},
}

// validateOther checks cover, climate and lock commands. Every listed
// parameter is required.
func validateOther(domain, name string, params, attrs map[string]any) (map[string]any, []string, error) {
	want, ok := commands[domain][name]
	if !ok {
		return nil, nil, invalid("/command", "enum", "%s is not a command of %s", name, domain)
	}
	for k := range params {
		if !slices.Contains(want, k) {
			return nil, nil, invalid("/params/"+k, "additional_property", "%s is not a parameter of %s", k, name)
		}
	}
	for _, k := range want {
		if _, ok := params[k]; !ok {
			return nil, nil, invalid("/params/"+k, "required", "%s needs %s", name, k)
		}
	}
	out := map[string]any{}
	var notes []string
	switch name {
	case "set_position":
		p, ok := integer(params["position"])
		if !ok || p < 0 || p > 100 {
			return nil, nil, invalid("/params/position", "maximum", "position must be an integer from 0 to 100")
		}
		if b, _ := attrs["supports_position"].(bool); attrs != nil && !b {
			return nil, nil, errorf(CodeNotSupported, "this cover can't be set to a position")
		}
		out["position"] = p
	case "set_temperature":
		t, ok := num(params["temperature"])
		if !ok || t < 5 || t > 35 {
			return nil, nil, invalid("/params/temperature", "maximum", "temperature must be a number from 5 to 35")
		}
		lo, hi := floatAttr(attrs, "min_temp", 5), floatAttr(attrs, "max_temp", 35)
		if c := math.Min(math.Max(t, lo), hi); c != t {
			notes = append(notes, fmt.Sprintf("temperature clamped to %g", c))
			t = c
		}
		out["temperature"] = t
	case "set_mode":
		m, _ := params["mode"].(string)
		if !slices.Contains(hvacModes, m) {
			return nil, nil, invalid("/params/mode", "enum", "mode must be off, heat, cool, auto, dry or fan_only")
		}
		if attrs != nil && !listed(attrs["hvac_modes"], m) {
			return nil, nil, errorf(CodeNotSupported, "this thermostat has no %s mode", m)
		}
		out["mode"] = m
	case "set_fan_mode", "set_swing_mode", "set_swing_horizontal_mode":
		param := want[0]
		v, _ := params[param].(string)
		if !optionName.MatchString(v) {
			return nil, nil, invalid("/params/"+param, "pattern", "%s must be a lowercase name such as auto", param)
		}
		if attrs != nil && !listed(attrs[param+"s"], v) {
			return nil, nil, errorf(CodeNotSupported, "this device has no %s %s", strings.ReplaceAll(param, "_", " "), v)
		}
		out[param] = v
	}
	return out, notes, nil
}

// hvacModes are the climate modes (entity-model §4.7).
var hvacModes = []string{"off", "heat", "cool", "auto", "dry", "fan_only"}

// optionName is the form of a fan or swing mode (schemas/command.v1.json).
var optionName = regexp.MustCompile(`^[a-z][a-z0-9_]{0,31}$`)

func listed(v any, s string) bool {
	switch l := v.(type) {
	case []any:
		return slices.Contains(l, any(s))
	case []string:
		return slices.Contains(l, s)
	}
	return false
}

func floatAttr(attrs map[string]any, key string, def float64) float64 {
	if n, ok := num(attrs[key]); ok {
		return n
	}
	return def
}

func checkRGB(v any) error {
	arr, ok := v.([]any)
	if !ok || len(arr) != 3 {
		return invalid("/params/rgb", "type", "rgb must be [r, g, b]")
	}
	for _, c := range arr {
		if n, ok := integer(c); !ok || n < 0 || n > 255 {
			return invalid("/params/rgb", "maximum", "rgb values must be integers from 0 to 255")
		}
	}
	return nil
}

func modes(attrs map[string]any, mode string) bool {
	return listed(attrs["supported_color_modes"], mode)
}

func intAttr(attrs map[string]any, key string, def int) int {
	if n, ok := integer(attrs[key]); ok {
		return n
	}
	return def
}

func num(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	}
	return 0, false
}

func integer(v any) (int, bool) {
	f, ok := num(v)
	if !ok || f != math.Trunc(f) || math.Abs(f) > 1e9 {
		return 0, false
	}
	return int(f), true
}

// PermitJoin opens pairing for seconds (1–254) and returns when it closes.
func (s *Service) PermitJoin(ctx context.Context, seconds int) (time.Time, error) {
	if err := requireAdmin(ctx); err != nil {
		return time.Time{}, err
	}
	if seconds < 1 || seconds > 254 {
		return time.Time{}, invalid("/seconds", "maximum", "seconds must be from 1 to 254")
	}
	if err := s.permitAll(ctx, seconds); err != nil {
		return time.Time{}, err
	}
	return s.clk.Now().Add(time.Duration(seconds) * time.Second).UTC().Truncate(time.Millisecond), nil
}

// StopPermitJoin closes pairing.
func (s *Service) StopPermitJoin(ctx context.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	return s.permitAll(ctx, 0)
}

// permitAll opens or closes pairing on every adapter. It fails only if no
// adapter could do it, so a stopped Zigbee adapter doesn't block pairing a
// Yeelight.
func (s *Service) permitAll(ctx context.Context, seconds int) error {
	var first error
	ok := false
	for _, a := range s.ads {
		if err := a.PermitJoin(ctx, seconds); err != nil {
			if first == nil {
				first = err
			}
			s.log.Warn("permit join failed", "adapter", a.Name(), "err", err)
			continue
		}
		ok = true
	}
	if ok || first == nil {
		return nil
	}
	return s.adapterCall(first)
}

func (s *Service) adapterCall(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, adapter.ErrUnavailable) || errors.Is(err, adapter.ErrTimeout) {
		return &Error{Code: CodeAdapterUnavailable, Detail: "the Zigbee adapter is not ready", Err: err}
	}
	return &Error{Code: CodeInternal, Detail: "the Zigbee adapter refused the request", Err: err}
}

// validateTimer checks timer helper commands (entity-model §4.10).
func validateTimer(name string, params map[string]any) (map[string]any, []string, error) {
	switch name {
	case "start":
		for k := range params {
			if k != "duration" {
				return nil, nil, invalid("/params/"+k, "additional_property", "%s is not a parameter of start", k)
			}
		}
		if v, ok := params["duration"]; ok {
			s, _ := v.(string)
			d, ok := rules.ParseDuration(s, false)
			if !ok || d <= 0 || d > rules.MaxDuration {
				return nil, nil, invalid("/params/duration", "pattern", "duration must be like 90s, 10m or 1h30m, at most 24h")
			}
			return map[string]any{"duration": s}, nil, nil
		}
		return map[string]any{}, nil, nil
	case "pause", "cancel":
		if len(params) > 0 {
			return nil, nil, invalid("/params", "additional_property", "%s takes no parameters", name)
		}
		return map[string]any{}, nil, nil
	}
	return nil, nil, invalid("/command", "enum", "%s is not a command of timer", name)
}

// CheckCommand checks a domain command for documents (rules.Checker). nil
// attrs check the shape only, not the device's capabilities.
func CheckCommand(domain, name string, params, attrs map[string]any) *rules.Problem {
	if params == nil {
		params = map[string]any{}
	}
	_, _, err := validate(domain, name, params, attrs)
	if err == nil {
		return nil
	}
	var e *Error
	if errors.As(err, &e) {
		if len(e.Fields) > 0 {
			return &rules.Problem{Path: e.Fields[0].Path, Code: e.Fields[0].Code, Message: e.Fields[0].Message}
		}
		return &rules.Problem{Path: "/command", Code: e.Code, Message: e.Detail}
	}
	return &rules.Problem{Path: "/command", Code: CodeOf(err), Message: err.Error()}
}

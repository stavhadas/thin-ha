package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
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
	if st, _ := s.states.Get(entityID); !st.Available {
		if s.ad.Status().State != adapter.StatusReady {
			return Accepted{}, errorf(CodeAdapterUnavailable, "the Zigbee adapter is not ready")
		}
		return Accepted{}, errorf(CodeEntityUnavailable, "%s is unavailable", entityID)
	}
	err = s.ad.Command(ctx, adapter.Command{DeviceID: e.DeviceID, Key: e.Property, Name: name, Params: params})
	switch {
	case err == nil:
		return Accepted{At: s.clk.Now(), Notes: notes}, nil
	case errors.Is(err, adapter.ErrNotSupported):
		return Accepted{}, &Error{Code: CodeNotSupported, Detail: fmt.Sprintf("%s can't do %s with these params", entityID, name), Err: err}
	case errors.Is(err, adapter.ErrUnknownDevice):
		return Accepted{}, &Error{Code: CodeEntityUnavailable, Detail: entityID + " is not on the network", Err: err}
	case errors.Is(err, adapter.ErrUnavailable), errors.Is(err, adapter.ErrTimeout):
		return Accepted{}, &Error{Code: CodeAdapterUnavailable, Detail: "the Zigbee adapter is not ready", Err: err}
	}
	return Accepted{}, &Error{Code: CodeInternal, Detail: "command failed", Err: err}
}

// validate checks a command against its domain (schemas/command.v1.json)
// and the entity's capabilities. It returns the params to send, with
// numbers normalized and out-of-range values clamped, and notes.
func validate(domain, name string, params, attrs map[string]any) (map[string]any, []string, error) {
	var allowed map[string]bool
	switch domain {
	case "switch":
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
		if modes(attrs, "onoff") {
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
		if !modes(attrs, "rgb") {
			return nil, nil, errorf(CodeNotSupported, "this light has no colour")
		}
		out["rgb"] = params["rgb"]
	}
	if v, ok := params["color_temp_kelvin"]; ok {
		k, ok := integer(v)
		if !ok || k < 1000 || k > 10000 {
			return nil, nil, invalid("/params/color_temp_kelvin", "maximum", "color_temp_kelvin must be an integer from 1000 to 10000")
		}
		if !modes(attrs, "color_temp") {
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
	switch m := attrs["supported_color_modes"].(type) {
	case []any:
		return slices.Contains(m, any(mode))
	case []string:
		return slices.Contains(m, mode)
	}
	return false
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
	if err := s.adapterCall(s.ad.PermitJoin(ctx, seconds)); err != nil {
		return time.Time{}, err
	}
	return s.clk.Now().Add(time.Duration(seconds) * time.Second).UTC().Truncate(time.Millisecond), nil
}

// StopPermitJoin closes pairing.
func (s *Service) StopPermitJoin(ctx context.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	return s.adapterCall(s.ad.PermitJoin(ctx, 0))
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

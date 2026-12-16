package service

import (
	"reflect"
	"testing"
)

func TestValidateOtherDomains(t *testing.T) {
	cover := map[string]any{"supports_position": true}
	trv := map[string]any{"hvac_modes": []any{"off", "heat"}, "min_temp": 5.0, "max_temp": 30.0}
	ac := map[string]any{"hvac_modes": []any{"off", "cool", "dry", "fan_only"}, "fan_modes": []any{"low", "high"},
		"swing_modes": []any{"stopped", "range_full"}}
	for _, c := range []struct {
		domain, name string
		params, attr map[string]any
		want         map[string]any
		notes        []string
		code         string
	}{
		{"cover", "open", nil, cover, map[string]any{}, nil, ""},
		{"cover", "stop", map[string]any{"position": 1.0}, cover, nil, nil, CodeValidation},
		{"cover", "set_position", map[string]any{"position": 40.0}, cover, map[string]any{"position": 40}, nil, ""},
		{"cover", "set_position", map[string]any{}, cover, nil, nil, CodeValidation},
		{"cover", "set_position", map[string]any{"position": 40.5}, cover, nil, nil, CodeValidation},
		{"cover", "set_position", map[string]any{"position": 101.0}, cover, nil, nil, CodeValidation},
		{"cover", "set_position", map[string]any{"position": 40.0}, map[string]any{"supports_position": false}, nil, nil, CodeNotSupported},
		{"cover", "turn_on", nil, cover, nil, nil, CodeValidation},
		{"climate", "set_temperature", map[string]any{"temperature": 21.5}, trv, map[string]any{"temperature": 21.5}, nil, ""},
		{"climate", "set_temperature", map[string]any{"temperature": 33.0}, trv, map[string]any{"temperature": 30.0}, []string{"temperature clamped to 30"}, ""},
		{"climate", "set_temperature", map[string]any{"temperature": 40.0}, trv, nil, nil, CodeValidation},
		{"climate", "set_temperature", map[string]any{"temperature": "warm"}, trv, nil, nil, CodeValidation},
		{"climate", "set_mode", map[string]any{"mode": "heat"}, trv, map[string]any{"mode": "heat"}, nil, ""},
		{"climate", "set_mode", map[string]any{"mode": "cool"}, trv, nil, nil, CodeNotSupported},
		{"climate", "set_mode", map[string]any{"mode": "dry"}, trv, nil, nil, CodeNotSupported},
		{"climate", "set_mode", map[string]any{"mode": "dry"}, ac, map[string]any{"mode": "dry"}, nil, ""},
		{"climate", "set_mode", map[string]any{"mode": "fan_only"}, ac, map[string]any{"mode": "fan_only"}, nil, ""},
		{"climate", "set_mode", map[string]any{"mode": "eco"}, ac, nil, nil, CodeValidation},
		{"climate", "set_fan_mode", map[string]any{"fan_mode": "high"}, ac, map[string]any{"fan_mode": "high"}, nil, ""},
		{"climate", "set_fan_mode", map[string]any{"fan_mode": "turbo"}, ac, nil, nil, CodeNotSupported},
		{"climate", "set_fan_mode", map[string]any{"fan_mode": "High!"}, ac, nil, nil, CodeValidation},
		{"climate", "set_fan_mode", map[string]any{"fan_mode": "high"}, trv, nil, nil, CodeNotSupported},
		{"climate", "set_fan_mode", map[string]any{}, ac, nil, nil, CodeValidation},
		{"climate", "set_swing_mode", map[string]any{"swing_mode": "range_full"}, ac, map[string]any{"swing_mode": "range_full"}, nil, ""},
		{"climate", "set_swing_horizontal_mode", map[string]any{"swing_horizontal_mode": "stopped"}, ac, nil, nil, CodeNotSupported},
		{"climate", "set_mode", map[string]any{"mode": "heat"}, map[string]any{"hvac_modes": []string{"heat"}}, map[string]any{"mode": "heat"}, nil, ""},
		{"lock", "unlock", nil, nil, map[string]any{}, nil, ""},
		{"lock", "unlock", map[string]any{"code": "1234"}, nil, nil, nil, CodeValidation},
		{"lock", "toggle", nil, nil, nil, nil, CodeValidation},
		{"light", "turn_on", map[string]any{"rgb": []any{255.0, 0.0, 0.0}}, map[string]any{"supported_color_modes": []any{"color_temp", "rgb"}},
			map[string]any{"rgb": []any{255.0, 0.0, 0.0}}, nil, ""},
		{"sensor", "turn_on", nil, nil, nil, nil, CodeValidation},
	} {
		params := c.params
		if params == nil {
			params = map[string]any{}
		}
		got, notes, err := validate(c.domain, c.name, params, c.attr)
		if CodeOf(err) != c.code && (err != nil || c.code != "") {
			t.Errorf("%s %s %v: err %v, want %s", c.domain, c.name, c.params, err, c.code)
			continue
		}
		if c.code == "" && (!reflect.DeepEqual(got, c.want) || !reflect.DeepEqual(notes, c.notes)) {
			t.Errorf("%s %s %v = %v %v, want %v %v", c.domain, c.name, c.params, got, notes, c.want, c.notes)
		}
	}
}

package sim

import (
	"reflect"
	"testing"
)

func TestFollow(t *testing.T) {
	for _, c := range []struct {
		state, set, want map[string]any
	}{
		{map[string]any{"color_mode": "xy", "color_temp": 300.0}, map[string]any{"color_temp": 250.0}, map[string]any{"color_mode": "color_temp", "color_temp": 300.0}},
		{map[string]any{"color_mode": "color_temp", "color": map[string]any{"x": 0.3, "y": 0.3}}, map[string]any{"color": map[string]any{"r": 255.0}},
			map[string]any{"color_mode": "xy", "color": map[string]any{"r": 255.0}}},
		{map[string]any{"state": "OPEN", "position": 100.0}, map[string]any{"state": "CLOSE"}, map[string]any{"state": "OPEN", "position": 0.0}},
		{map[string]any{"state": "CLOSE", "position": 0.0}, map[string]any{"state": "OPEN"}, map[string]any{"state": "CLOSE", "position": 100.0}},
		{map[string]any{"state": "OPEN", "position": 100.0}, map[string]any{"position": 0.0}, map[string]any{"state": "CLOSE", "position": 100.0}},
		{map[string]any{"state": "LOCK", "lock_state": "locked"}, map[string]any{"state": "UNLOCK"}, map[string]any{"state": "LOCK", "lock_state": "unlocked"}},
		{map[string]any{"state": "UNLOCK", "lock_state": "unlocked"}, map[string]any{"state": "LOCK"}, map[string]any{"state": "UNLOCK", "lock_state": "locked"}},
		{map[string]any{"state": "OFF"}, map[string]any{"state": "ON", "color_temp": 200.0}, map[string]any{"state": "OFF"}},
	} {
		follow(c.state, c.set)
		if !reflect.DeepEqual(c.state, c.want) {
			t.Errorf("follow(%v) = %v, want %v", c.set, c.state, c.want)
		}
	}
}

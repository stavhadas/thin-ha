package rules

import (
	"encoding/json"
	"fmt"
	"time"
)

// MaxSceneTargets bounds a scene (rule-format §7).
const MaxSceneTargets = 100

// Scene is a scene document (rule-format §7).
type Scene struct {
	Version int
	Name    string
	Targets []Target
}

// Target is one command of a scene.
type Target struct {
	Entity  string
	Command string
	Params  map[string]any
}

// ParseScene decodes and checks a scene document.
func ParseScene(raw json.RawMessage, c Checker) (Scene, []Problem) {
	d := &decoder{}
	var s Scene
	o := d.object("", raw)
	if o == nil {
		return s, d.problems
	}
	s.Version = d.version(o)
	s.Name = o.str("name", true, 1, MaxNameLength)
	for i, raw := range o.list("targets", true, 1, MaxSceneTargets) {
		t := d.object(fmt.Sprintf("/targets/%d", i), raw)
		if t == nil {
			continue
		}
		var x Target
		x.Entity, x.Command, x.Params = t.command(c)
		t.done()
		s.Targets = append(s.Targets, x)
	}
	o.done()
	return s, d.problems
}

// Helper types (rule-format §8).
const (
	HelperToggle = "toggle"
	HelperTimer  = "timer"
)

// Helper is a toggle or timer helper document (rule-format §8).
type Helper struct {
	Version         int
	Type            string
	Name            string
	Slug            string
	Initial         string        // toggle: on, off or restore
	DefaultDuration time.Duration // timer
	Restore         bool          // timer
}

// EntityID is the helper's entity: <type>.<slug>.
func (h Helper) EntityID() string { return h.Type + "." + h.Slug }

// ParseHelper decodes and checks a helper document.
func ParseHelper(raw json.RawMessage) (Helper, []Problem) {
	d := &decoder{}
	var h Helper
	o := d.object("", raw)
	if o == nil {
		return h, d.problems
	}
	h.Version = d.version(o)
	h.Type = o.oneOf("type", true, HelperToggle, HelperTimer)
	h.Name = o.str("name", true, 1, MaxNameLength)
	h.Slug = o.match("slug", true, slugRe, "1 to 50 lowercase letters, digits or _")
	switch h.Type {
	case HelperToggle:
		h.Initial = "restore"
		if o.has("initial") {
			h.Initial = o.oneOf("initial", false, "on", "off", "restore")
		}
	case HelperTimer:
		h.DefaultDuration = o.duration("default_duration", true, false, MaxDuration)
		h.Restore = true
		if b := o.boolean("restore"); b != nil {
			h.Restore = *b
		}
	default:
		o.markAll()
	}
	o.done()
	return h, d.problems
}

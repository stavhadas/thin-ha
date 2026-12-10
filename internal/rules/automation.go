package rules

import (
	"encoding/json"
	"fmt"
	"time"
)

// Limits of automation documents (rule-format §2).
const (
	MaxTriggers      = 10
	MaxConditions    = 20
	MaxActions       = 50  // in one list
	MaxTotalActions  = 100 // including nested ones
	MaxDepth         = 3   // if actions and and/or/not groups
	MaxNameLength    = 100
	MaxDescription   = 500
	MaxNotifyTitle   = 100
	MaxNotifyMessage = 1000
)

// Run modes (rule-format §6.1).
const (
	ModeSingle  = "single"
	ModeRestart = "restart"
)

// Automation is an automation document (rule-format §2).
type Automation struct {
	Version     int
	Name        string
	Description string
	Enabled     bool
	Mode        string
	Triggers    []Trigger
	Conditions  []Condition
	Actions     []Action
}

// Trigger is one trigger (§3). Type picks the fields that apply.
type Trigger struct {
	Type      string // state, event, time, sun, numeric
	Entity    string
	Attribute string
	From, To  Values        // state
	EventType Values        // event
	For       time.Duration // state, numeric
	At        Clock         // time
	Weekdays  []time.Weekday
	Event     string        // sun: sunrise or sunset
	Offset    time.Duration // sun
	Above     *float64      // numeric
	Below     *float64
}

// Condition is one condition (§4).
type Condition struct {
	Type       string // state, numeric, time, sun, and, or, not
	Entity     string
	Attribute  string
	Is         Values
	For        time.Duration
	Above      *float64
	Below      *float64
	After      *Clock // time
	Before     *Clock
	Weekdays   []time.Weekday
	SunAfter   string // sun: sunrise or sunset
	SunBefore  string
	AfterOff   time.Duration
	BeforeOff  time.Duration
	Conditions []Condition // and, or, not
}

// Action is one action (§5).
type Action struct {
	Type            string // command, scene, delay, wait, notify, if
	Entity          string
	Command         string
	Params          map[string]any
	ContinueOnError bool
	Scene           string
	Duration        time.Duration // delay
	Until           *Condition    // wait
	Timeout         time.Duration
	OnTimeout       string // stop or continue
	Title, Message  string // notify
	Conditions      []Condition
	Then, Else      []Action
}

// ParseAutomation decodes and checks an automation document. It returns
// the document and nil, or the problems.
func ParseAutomation(raw json.RawMessage, c Checker) (Automation, []Problem) {
	d := &decoder{}
	a := d.automation(raw, c)
	return a, d.problems
}

func (d *decoder) automation(raw json.RawMessage, c Checker) Automation {
	var a Automation
	o := d.object("", raw)
	if o == nil {
		return a
	}
	for _, k := range []string{"template", "inputs", "$inputs"} { // rule-format §10
		if o.has(k) {
			o.used[k] = true
			d.fail(o.at(k), CodeReserved, "%s is reserved for automation templates", k)
		}
	}
	a.Version = d.version(o)
	a.Name = o.str("name", true, 1, MaxNameLength)
	a.Description = o.str("description", false, 0, MaxDescription)
	a.Enabled = true
	if b := o.boolean("enabled"); b != nil {
		a.Enabled = *b
	}
	a.Mode = ModeSingle
	if o.has("mode") {
		a.Mode = o.oneOf("mode", false, ModeSingle, ModeRestart)
	}
	for i, t := range o.list("triggers", true, 1, MaxTriggers) {
		a.Triggers = append(a.Triggers, d.trigger(fmt.Sprintf("/triggers/%d", i), t, c))
	}
	for i, t := range o.list("conditions", false, 0, MaxConditions) {
		a.Conditions = append(a.Conditions, d.condition(fmt.Sprintf("/conditions/%d", i), t, c, 1))
	}
	total := 0
	a.Actions = d.actions(o, "actions", true, c, 1, &total)
	if total > MaxTotalActions {
		d.fail("/actions", CodeTooMany, "an automation can have at most %d actions, nested ones included", MaxTotalActions)
	}
	o.done()
	return a
}

func (d *decoder) version(o *object) int {
	if !o.require("version") {
		return 0
	}
	n := o.number("version")
	if n == nil || *n != 1 {
		d.fail("/version", CodeEnum, "version must be 1")
		return 0
	}
	return 1
}

func (d *decoder) trigger(path string, raw json.RawMessage, c Checker) Trigger {
	var t Trigger
	o := d.object(path, raw)
	if o == nil {
		return t
	}
	t.Type = o.oneOf("type", true, "state", "event", "time", "sun", "numeric")
	switch t.Type {
	case "state":
		t.Entity, _, _ = o.entity("entity", c)
		t.Attribute = o.match("attribute", false, attributeRe, "an attribute name")
		t.From = o.values("from", false)
		t.To = o.values("to", false)
		t.For = o.duration("for", false, false, MaxDuration)
	case "event":
		var domain string
		t.Entity, domain, _ = o.entity("entity", c)
		if domain != "" && domain != "event" && domain != "timer" {
			d.fail(o.at("entity"), CodeDomain, "event triggers need a button (event) or timer entity")
		}
		t.EventType = o.values("event_type", false)
	case "time":
		if at := o.clock("at", true); at != nil {
			t.At = *at
		}
		t.Weekdays = o.weekdays("weekdays")
	case "sun":
		t.Event = o.oneOf("event", true, "sunrise", "sunset")
		t.Offset = o.duration("offset", false, true, MaxOffset)
	case "numeric":
		t.Entity, _, _ = o.entity("entity", c)
		t.Attribute = o.match("attribute", false, attributeRe, "an attribute name")
		t.Above, t.Below = d.bounds(o)
		t.For = o.duration("for", false, false, MaxDuration)
	default:
		o.markAll()
	}
	o.done()
	return t
}

// bounds reads above and below: at least one, and above < below.
func (d *decoder) bounds(o *object) (above, below *float64) {
	above, below = o.number("above"), o.number("below")
	switch {
	case !o.has("above") && !o.has("below"):
		d.fail(o.at("above"), CodeRequired, "give above, below or both")
	case above != nil && below != nil && *above >= *below:
		d.fail(o.at("below"), CodeRange, "below must be greater than above")
	}
	return above, below
}

// markAll ignores the rest of an object whose type is already wrong.
func (o *object) markAll() {
	for k := range o.m {
		o.used[k] = true
	}
}

func (d *decoder) condition(path string, raw json.RawMessage, c Checker, depth int) Condition {
	var k Condition
	o := d.object(path, raw)
	if o == nil {
		return k
	}
	k.Type = o.oneOf("type", true, "state", "numeric", "time", "sun", "and", "or", "not")
	switch k.Type {
	case "state":
		k.Entity, _, _ = o.entity("entity", c)
		k.Attribute = o.match("attribute", false, attributeRe, "an attribute name")
		k.Is = o.values("is", true)
		k.For = o.duration("for", false, false, MaxDuration)
	case "numeric":
		k.Entity, _, _ = o.entity("entity", c)
		k.Attribute = o.match("attribute", false, attributeRe, "an attribute name")
		k.Above, k.Below = d.bounds(o)
	case "time":
		k.After = o.clock("after", false)
		k.Before = o.clock("before", false)
		k.Weekdays = o.weekdays("weekdays")
		if !o.has("after") && !o.has("before") && !o.has("weekdays") {
			d.fail(o.at("after"), CodeRequired, "give after, before or weekdays")
		}
	case "sun":
		if o.has("after") {
			k.SunAfter = o.oneOf("after", false, "sunrise", "sunset")
		}
		if o.has("before") {
			k.SunBefore = o.oneOf("before", false, "sunrise", "sunset")
		}
		k.AfterOff = o.duration("after_offset", false, true, MaxOffset)
		k.BeforeOff = o.duration("before_offset", false, true, MaxOffset)
		switch {
		case !o.has("after") && !o.has("before"):
			d.fail(o.at("after"), CodeRequired, "give after, before or both")
		case o.has("after_offset") && !o.has("after"):
			d.fail(o.at("after"), CodeRequired, "after_offset needs after")
		case o.has("before_offset") && !o.has("before"):
			d.fail(o.at("before"), CodeRequired, "before_offset needs before")
		}
	case "and", "or", "not":
		if depth > MaxDepth {
			d.fail(path, CodeDepth, "conditions can be nested at most %d levels deep", MaxDepth)
		}
		for i, raw := range o.list("conditions", true, 1, MaxConditions) {
			k.Conditions = append(k.Conditions, d.condition(fmt.Sprintf("%s/conditions/%d", path, i), raw, c, depth+1))
		}
	default:
		o.markAll()
	}
	o.done()
	return k
}

// actions reads a list of 1–50 actions; total counts every action read.
func (d *decoder) actions(o *object, key string, required bool, c Checker, depth int, total *int) []Action {
	var out []Action
	for i, raw := range o.list(key, required, 1, MaxActions) {
		out = append(out, d.action(fmt.Sprintf("%s/%d", o.at(key), i), raw, c, depth, total))
	}
	return out
}

func (d *decoder) action(path string, raw json.RawMessage, c Checker, depth int, total *int) Action {
	*total++
	var a Action
	o := d.object(path, raw)
	if o == nil {
		return a
	}
	a.Type = o.oneOf("type", true, "command", "scene", "delay", "wait", "notify", "if")
	coe := func() {
		if b := o.boolean("continue_on_error"); b != nil {
			a.ContinueOnError = *b
		}
	}
	switch a.Type {
	case "command":
		a.Entity, a.Command, a.Params = o.command(c)
		coe()
	case "scene":
		a.Scene = o.match("scene", true, sceneIDRe, "a scene ID")
		if sceneIDRe.MatchString(a.Scene) && !c.Scene(a.Scene) {
			d.fail(o.at("scene"), CodeSceneNotFound, "%s does not exist", a.Scene)
		}
		coe()
	case "delay":
		a.Duration = o.duration("duration", true, false, MaxDuration)
	case "wait":
		if o.require("until") {
			raw, _ := o.raw("until")
			k := d.condition(o.at("until"), raw, c, depth)
			a.Until = &k
		}
		a.Timeout = o.duration("timeout", true, false, MaxDuration)
		a.OnTimeout = "stop"
		if o.has("on_timeout") {
			a.OnTimeout = o.oneOf("on_timeout", false, "stop", "continue")
		}
	case "notify":
		a.Title = o.str("title", true, 1, MaxNotifyTitle)
		a.Message = o.str("message", false, 0, MaxNotifyMessage)
		coe()
	case "if":
		if depth > MaxDepth {
			d.fail(path, CodeDepth, "if actions can be nested at most %d levels deep", MaxDepth)
		}
		for i, raw := range o.list("conditions", true, 1, MaxConditions) {
			a.Conditions = append(a.Conditions, d.condition(fmt.Sprintf("%s/conditions/%d", path, i), raw, c, depth+1))
		}
		a.Then = d.actions(o, "then", true, c, depth+1, total)
		a.Else = d.actions(o, "else", false, c, depth+1, total)
	default:
		o.markAll()
	}
	o.done()
	return a
}

// Entities returns every entity an automation refers to, with the path of
// the first reference.
func (a Automation) Entities() map[string]string {
	out := map[string]string{}
	add := func(id, path string) {
		if _, ok := out[id]; !ok && id != "" {
			out[id] = path
		}
	}
	for i, t := range a.Triggers {
		add(t.Entity, fmt.Sprintf("/triggers/%d/entity", i))
	}
	var conds func(prefix string, list []Condition)
	conds = func(prefix string, list []Condition) {
		for i, k := range list {
			p := fmt.Sprintf("%s/%d", prefix, i)
			add(k.Entity, p+"/entity")
			conds(p+"/conditions", k.Conditions)
		}
	}
	conds("/conditions", a.Conditions)
	var acts func(prefix string, list []Action)
	acts = func(prefix string, list []Action) {
		for i, x := range list {
			p := fmt.Sprintf("%s/%d", prefix, i)
			add(x.Entity, p+"/entity")
			if x.Until != nil {
				add(x.Until.Entity, p+"/until/entity")
				conds(p+"/until/conditions", x.Until.Conditions)
			}
			conds(p+"/conditions", x.Conditions)
			acts(p+"/then", x.Then)
			acts(p+"/else", x.Else)
		}
	}
	acts("/actions", a.Actions)
	return out
}

// Scenes returns every scene an automation applies, with the path of the
// first reference.
func (a Automation) Scenes() map[string]string {
	out := map[string]string{}
	var acts func(prefix string, list []Action)
	acts = func(prefix string, list []Action) {
		for i, x := range list {
			p := fmt.Sprintf("%s/%d", prefix, i)
			if _, ok := out[x.Scene]; x.Scene != "" && !ok {
				out[x.Scene] = p + "/scene"
			}
			acts(p+"/then", x.Then)
			acts(p+"/else", x.Else)
		}
	}
	acts("/actions", a.Actions)
	return out
}

// Package rules is the document model of automations, scenes and helpers
// (docs/rule-format.md, schemas/*.v1.json): strict decoding into typed
// structs, and the checks of the schemas plus the server checks the
// schemas can't express. It has no runtime JSON-Schema dependency; a test
// runs every schemas/examples fixture through it and must agree with Ajv
// (CT-2).
package rules

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Problem is one reason a document is invalid, or a broken reference in a
// saved one (rule-format §6.5). Path is a JSON pointer into the document.
type Problem struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
}

// Problem codes besides the commands' own (contracts.md §2.5).
const (
	CodeRequired       = "required"
	CodeType           = "type"
	CodeUnknownField   = "additional_property"
	CodeEnum           = "enum"
	CodeLength         = "length"
	CodeItems          = "items"
	CodeUnique         = "unique"
	CodePattern        = "pattern"
	CodeRange          = "range"
	CodeDepth          = "max_depth"
	CodeTooMany        = "max_actions"
	CodeEntityNotFound = "entity_not_found"
	CodeSceneNotFound  = "scene_not_found"
	CodeDomain         = "domain"
	CodeReserved       = "reserved"
)

// Checker answers the server checks that need the registry. Shape-only
// validation (the fixtures) uses a checker that takes the domain from the
// entity ID and says every reference exists.
type Checker interface {
	// Entity returns an entity's domain and fixed attributes; ok is false
	// if it doesn't exist. nil attrs skip the device's capability checks.
	Entity(id string) (domain string, attrs map[string]any, ok bool)
	// Scene reports whether a scene exists.
	Scene(id string) bool
	// Command checks a domain command; the problem's path is relative to
	// the command (e.g. /params/brightness_pct).
	Command(domain, name string, params, attrs map[string]any) *Problem
}

// decoder collects problems while walking a document.
type decoder struct {
	problems []Problem
}

func (d *decoder) fail(path, code, format string, args ...any) {
	d.problems = append(d.problems, Problem{Path: path, Code: code, Message: fmt.Sprintf(format, args...)})
}

// object is one JSON object being decoded; done reports unknown fields.
type object struct {
	d    *decoder
	path string
	m    map[string]json.RawMessage
	used map[string]bool
}

func (d *decoder) object(path string, raw json.RawMessage) *object {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		d.fail(path, CodeType, "must be an object")
		return nil
	}
	return &object{d: d, path: path, m: m, used: map[string]bool{}}
}

func (o *object) at(key string) string { return o.path + "/" + key }

func (o *object) raw(key string) (json.RawMessage, bool) {
	o.used[key] = true
	v, ok := o.m[key]
	if ok && bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		o.d.fail(o.at(key), CodeType, "%s can't be null", key)
		return nil, false
	}
	return v, ok
}

func (o *object) has(key string) bool {
	_, ok := o.m[key]
	return ok
}

func (o *object) require(key string) bool {
	if !o.has(key) {
		o.used[key] = true
		o.d.fail(o.at(key), CodeRequired, "%s is required", key)
		return false
	}
	return true
}

// str reads a string field of at most max characters (and at least min).
func (o *object) str(key string, required bool, minLen, maxLen int) string {
	if required && !o.require(key) {
		return ""
	}
	v, ok := o.raw(key)
	if !ok {
		return ""
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		o.d.fail(o.at(key), CodeType, "%s must be a string", key)
		return ""
	}
	if n := utf8.RuneCountInString(s); n < minLen || n > maxLen {
		o.d.fail(o.at(key), CodeLength, "%s must have %d to %d characters", key, minLen, maxLen)
	}
	return s
}

// match reads a string field that must match re.
func (o *object) match(key string, required bool, re *regexp.Regexp, what string) string {
	s := o.str(key, required, 0, 1000)
	if o.has(key) && !re.MatchString(s) {
		o.d.fail(o.at(key), CodePattern, "%s must be %s", key, what)
	}
	return s
}

// oneOf reads a string field that must be one of values.
func (o *object) oneOf(key string, required bool, values ...string) string {
	s := o.str(key, required, 0, 100)
	if o.has(key) && !slices.Contains(values, s) {
		o.d.fail(o.at(key), CodeEnum, "%s must be one of %s", key, strings.Join(values, ", "))
	}
	return s
}

func (o *object) number(key string) *float64 {
	v, ok := o.raw(key)
	if !ok {
		return nil
	}
	var f float64
	if err := json.Unmarshal(v, &f); err != nil || math.IsInf(f, 0) {
		o.d.fail(o.at(key), CodeType, "%s must be a number", key)
		return nil
	}
	return &f
}

func (o *object) boolean(key string) *bool {
	v, ok := o.raw(key)
	if !ok {
		return nil
	}
	var b bool
	if err := json.Unmarshal(v, &b); err != nil {
		o.d.fail(o.at(key), CodeType, "%s must be true or false", key)
		return nil
	}
	return &b
}

// list reads an array field of minItems to maxItems raw items.
func (o *object) list(key string, required bool, minItems, maxItems int) []json.RawMessage {
	if required && !o.require(key) {
		return nil
	}
	v, ok := o.raw(key)
	if !ok {
		return nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(v, &items); err != nil || items == nil {
		o.d.fail(o.at(key), CodeType, "%s must be a list", key)
		return nil
	}
	if len(items) < minItems || len(items) > maxItems {
		o.d.fail(o.at(key), CodeItems, "%s must have %d to %d items", key, minItems, maxItems)
	}
	return items
}

// params reads an optional JSON object of command parameters.
func (o *object) params(key string) map[string]any {
	v, ok := o.raw(key)
	if !ok {
		return nil
	}
	var p map[string]any
	if err := json.Unmarshal(v, &p); err != nil || p == nil {
		o.d.fail(o.at(key), CodeType, "%s must be an object", key)
		return nil
	}
	return p
}

// done reports every field that wasn't read (additionalProperties: false).
func (o *object) done() {
	keys := make([]string, 0, len(o.m))
	for k := range o.m {
		if !o.used[k] {
			keys = append(keys, k)
		}
	}
	slices.Sort(keys)
	for _, k := range keys {
		o.d.fail(o.at(k), CodeUnknownField, "unknown field %s", k)
	}
}

// Values is one value or a list of values (common.json state_match); nil
// matches anything.
type Values []string

// values reads a state_match field: a string of 1–100 characters, or a list
// of 1–20 unique ones.
func (o *object) values(key string, required bool) Values {
	if required && !o.require(key) {
		return nil
	}
	v, ok := o.raw(key)
	if !ok {
		return nil
	}
	var one string
	if json.Unmarshal(v, &one) == nil {
		if n := utf8.RuneCountInString(one); n < 1 || n > 100 {
			o.d.fail(o.at(key), CodeLength, "%s must have 1 to 100 characters", key)
		}
		return Values{one}
	}
	var list []string
	if err := json.Unmarshal(v, &list); err != nil || list == nil {
		o.d.fail(o.at(key), CodeType, "%s must be a string or a list of strings", key)
		return nil
	}
	if len(list) < 1 || len(list) > 20 {
		o.d.fail(o.at(key), CodeItems, "%s must have 1 to 20 values", key)
	}
	for i, s := range list {
		if n := utf8.RuneCountInString(s); n < 1 || n > 100 {
			o.d.fail(fmt.Sprintf("%s/%d", o.at(key), i), CodeLength, "values must have 1 to 100 characters")
		}
		if slices.Index(list, s) < i {
			o.d.fail(fmt.Sprintf("%s/%d", o.at(key), i), CodeUnique, "%s is listed twice", s)
		}
	}
	return list
}

// Match reports whether v allows s (nil allows anything).
func (v Values) Match(s string) bool { return v == nil || slices.Contains(v, s) }

// Names reports whether v names s explicitly.
func (v Values) Names(s string) bool { return slices.Contains(v, s) }

var (
	entityIDRe  = regexp.MustCompile(`^[a-z][a-z_]{0,30}\.[a-z0-9_]{1,100}$`)
	attributeRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
	durationRe  = regexp.MustCompile(`^(\d+h)?(\d+m)?(\d+s)?$`)
	timeOfDayRe = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)
	sceneIDRe   = regexp.MustCompile(`^scn_[0-9A-HJKMNP-TV-Z]{26}$`)
	slugRe      = regexp.MustCompile(`^[a-z0-9_]{1,50}$`)
	commandRe   = regexp.MustCompile(`^[a-z][a-z_]{0,31}$`)
)

// Weekdays in the documents' spelling, Sunday first as in time.Weekday.
var Weekdays = []string{"sun", "mon", "tue", "wed", "thu", "fri", "sat"}

// MaxDuration bounds for, delay, wait timeouts and timers; MaxOffset bounds
// sun offsets (rule-format §2).
const (
	MaxDuration = 24 * time.Hour
	MaxOffset   = 6 * time.Hour
)

// ParseDuration reads a common.json duration ("90s", "1h30m"). With signed,
// a leading minus is allowed.
func ParseDuration(s string, signed bool) (time.Duration, bool) {
	neg := false
	if signed && strings.HasPrefix(s, "-") {
		neg, s = true, s[1:]
	}
	if s == "" || len(s) > 16 || s[0] < '0' || s[0] > '9' || !durationRe.MatchString(s) {
		return 0, false
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, false
	}
	if neg {
		d = -d
	}
	return d, true
}

// duration reads a duration field of at most limit (±limit when signed).
func (o *object) duration(key string, required, signed bool, limit time.Duration) time.Duration {
	s := o.str(key, required, 0, 17)
	if !o.has(key) {
		return 0
	}
	d, ok := ParseDuration(s, signed)
	switch {
	case !ok:
		o.d.fail(o.at(key), CodePattern, "%s must be a duration like 90s, 10m or 1h30m", key)
	case d > limit || d < -limit:
		o.d.fail(o.at(key), CodeRange, "%s can be at most %s", key, limit)
	}
	return d
}

// weekdays reads a list of 1–7 unique weekdays.
func (o *object) weekdays(key string) []time.Weekday {
	items := o.list(key, false, 1, 7)
	var out []time.Weekday
	for i, raw := range items {
		var s string
		_ = json.Unmarshal(raw, &s)
		n := slices.Index(Weekdays, s)
		p := fmt.Sprintf("%s/%d", o.at(key), i)
		switch {
		case n < 0:
			o.d.fail(p, CodeEnum, "weekdays are mon, tue, wed, thu, fri, sat and sun")
		case slices.Contains(out, time.Weekday(n)):
			o.d.fail(p, CodeUnique, "%s is listed twice", s)
		default:
			out = append(out, time.Weekday(n))
		}
	}
	return out
}

// Clock is a local time of day.
type Clock struct{ Hour, Minute int }

func (o *object) clock(key string, required bool) *Clock {
	s := o.match(key, required, timeOfDayRe, "a time like 07:30")
	if !o.has(key) || !timeOfDayRe.MatchString(s) {
		return nil
	}
	return &Clock{Hour: int(s[0]-'0')*10 + int(s[1]-'0'), Minute: int(s[3]-'0')*10 + int(s[4]-'0')}
}

func domainOf(entity string) string {
	d, _, _ := strings.Cut(entity, ".")
	return d
}

// entity reads an entity ID and checks it exists; it returns the domain and
// fixed attributes.
func (o *object) entity(key string, c Checker) (id, domain string, attrs map[string]any) {
	id = o.match(key, true, entityIDRe, "an entity ID")
	if !entityIDRe.MatchString(id) {
		return id, "", nil
	}
	domain, attrs, ok := c.Entity(id)
	if !ok {
		o.d.fail(o.at(key), CodeEntityNotFound, "%s does not exist", id)
	}
	return id, domain, attrs
}

// command reads a targeted command (command.v1.json targeted) into a.
func (o *object) command(c Checker) (entity, name string, params map[string]any) {
	entity, domain, attrs := o.entity("entity", c)
	name = o.match("command", true, commandRe, "a command name")
	params = o.params("params")
	if domain == "" || name == "" || !commandRe.MatchString(name) {
		return entity, name, params
	}
	if p := c.Command(domain, name, params, attrs); p != nil {
		path := o.at("command")
		if p.Path != "" && p.Path != "/command" {
			path = o.path + p.Path
		}
		o.d.fail(path, p.Code, "%s", p.Message)
	}
	return entity, name, params
}

// ShapeOnly is the Checker of schema-only validation: the domain comes from
// the entity ID, every entity and scene exists, and device capabilities
// aren't checked. command checks a command's shape.
func ShapeOnly(command func(domain, name string, params map[string]any) *Problem) Checker {
	return shapeOnly{command}
}

type shapeOnly struct {
	command func(domain, name string, params map[string]any) *Problem
}

func (shapeOnly) Entity(id string) (string, map[string]any, bool) { return domainOf(id), nil, true }
func (shapeOnly) Scene(string) bool                               { return true }
func (s shapeOnly) Command(domain, name string, params, _ map[string]any) *Problem {
	return s.command(domain, name, params)
}

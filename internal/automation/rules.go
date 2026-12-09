package automation

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"
)

// FileName is the rule file in the data directory. M1 reads rules from it;
// the automations API arrives in M2.
const FileName = "automations.json"

// Rule is the M1 subset of an automation document (rule-format.md §2):
// state triggers and command actions, no conditions.
type Rule struct {
	Version  int       `json:"version"`
	Name     string    `json:"name"`
	Enabled  *bool     `json:"enabled"`
	Mode     string    `json:"mode"`
	Triggers []Trigger `json:"triggers"`
	Actions  []Action  `json:"actions"`
}

// Trigger is a state trigger (§3.1) without for or attribute.
type Trigger struct {
	Type   string `json:"type"`
	Entity string `json:"entity"`
	From   Values `json:"from"`
	To     Values `json:"to"`

	// Not run yet; a rule that sets them is rejected.
	Attribute *string         `json:"attribute"`
	For       json.RawMessage `json:"for"`
}

// Action is a command action (§5).
type Action struct {
	Type            string         `json:"type"`
	Entity          string         `json:"entity"`
	Command         string         `json:"command"`
	Params          map[string]any `json:"params"`
	ContinueOnError bool           `json:"continue_on_error"`
}

// Values is one value or a list of values; nil matches anything.
type Values []string

// UnmarshalJSON accepts a string, number, bool or a list of them.
func (v *Values) UnmarshalJSON(b []byte) error {
	var list []any
	if err := json.Unmarshal(b, &list); err != nil || list == nil {
		var one any
		if err := json.Unmarshal(b, &one); err != nil {
			return err
		}
		list = []any{one}
	}
	if len(list) == 0 {
		return errors.New("from/to can't be an empty list")
	}
	for _, x := range list {
		switch x.(type) {
		case string, float64, bool:
		default:
			return errors.New("from/to values must be strings, numbers or booleans")
		}
		*v = append(*v, format(x))
	}
	return nil
}

// format compares values as strings (§3.1); numbers are formatted.
func format(x any) string {
	if s, ok := x.(string); ok {
		return s
	}
	b, _ := json.Marshal(x)
	return string(b)
}

func (v Values) match(s string) bool {
	if v == nil {
		return true
	}
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

func (v Values) names(s string) bool {
	for _, x := range v {
		if x == s {
			return true
		}
	}
	return false
}

// unsupported are document fields M1 doesn't run yet.
var unsupported = []string{"conditions"}

// LoadFile reads the rules in path, a JSON array of automation documents.
// A missing file means no rules. Rules that use features M1 doesn't
// support are returned in errs and left out.
func LoadFile(path string) (rules []Rule, errs []error, err error) {
	b, err := os.ReadFile(path) //nolint:gosec // the path is the core's own data dir
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, fmt.Errorf("automation: %w", err)
	}
	return Parse(b)
}

// Parse reads a JSON array of automation documents.
func Parse(b []byte) (rules []Rule, errs []error, err error) {
	var docs []json.RawMessage
	if err := json.Unmarshal(b, &docs); err != nil {
		return nil, nil, fmt.Errorf("automation: the file must be a JSON array of automations: %w", err)
	}
	for i, raw := range docs {
		r, err := parseRule(raw)
		if err != nil {
			errs = append(errs, fmt.Errorf("automation %d: %w", i, err))
			continue
		}
		rules = append(rules, r)
	}
	return rules, errs, nil
}

func parseRule(raw json.RawMessage) (Rule, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Rule{}, err
	}
	for _, f := range unsupported {
		if v, ok := fields[f]; ok && strings.TrimSpace(string(v)) != "[]" {
			return Rule{}, fmt.Errorf("%s are not supported yet (M2)", f)
		}
	}
	var r Rule
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&r); err != nil {
		return Rule{}, err
	}
	switch {
	case r.Version != 1:
		return r, fmt.Errorf("version must be 1")
	case r.Name == "" || utf8.RuneCountInString(r.Name) > 100:
		return r, fmt.Errorf("name must be 1-100 characters")
	case r.Mode != "" && r.Mode != "single" && r.Mode != "restart":
		return r, fmt.Errorf("mode must be single or restart")
	case len(r.Triggers) < 1 || len(r.Triggers) > 10:
		return r, fmt.Errorf("1-10 triggers")
	case len(r.Actions) < 1 || len(r.Actions) > 50:
		return r, fmt.Errorf("1-50 actions")
	}
	for i, t := range r.Triggers {
		if t.Type != "state" || t.Entity == "" || t.Attribute != nil || t.For != nil {
			return r, fmt.Errorf("trigger %d: only state triggers with an entity, without attribute or for, are supported yet", i)
		}
	}
	for i, a := range r.Actions {
		if a.Type != "command" || a.Entity == "" || a.Command == "" {
			return r, fmt.Errorf("action %d: only command actions are supported yet", i)
		}
		for k, p := range a.Params {
			r.Actions[i].Params[k] = toFloat(p)
		}
	}
	return r, nil
}

func toFloat(v any) any {
	if n, ok := v.(json.Number); ok {
		f, _ := n.Float64() // a json.Number always parses
		return f
	}
	if l, ok := v.([]any); ok {
		for i := range l {
			l[i] = toFloat(l[i])
		}
	}
	return v
}

func (r Rule) enabled() bool { return r.Enabled == nil || *r.Enabled }

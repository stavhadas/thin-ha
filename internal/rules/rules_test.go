package rules

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeChecker knows a few entities and one scene; commands are fine unless
// named "bad".
type fakeChecker struct{}

func (fakeChecker) Entity(id string) (string, map[string]any, bool) {
	switch id {
	case "switch.a", "light.b", "sensor.t", "event.btn", "timer.laundry", "binary_sensor.door":
		return domainOf(id), map[string]any{}, true
	}
	return "", nil, false
}

func (fakeChecker) Scene(id string) bool { return id == "scn_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2" }

func (fakeChecker) Command(_, name string, params, _ map[string]any) *Problem {
	if name == "bad" {
		return &Problem{Path: "/params/x", Code: "additional_property", Message: "no"}
	}
	if _, ok := params["unsupported"]; ok {
		return &Problem{Path: "/command", Code: "not_supported", Message: "no"}
	}
	return nil
}

func doc(triggers, conditions, actions string) string {
	s := `{"version":1,"name":"t","triggers":` + triggers + `,"actions":` + actions
	if conditions != "" {
		s += `,"conditions":` + conditions
	}
	return s + "}"
}

const (
	timeTrig = `[{"type":"time","at":"07:00"}]`
	delay    = `[{"type":"delay","duration":"1s"}]`
)

func codes(p []Problem) []string {
	var out []string
	for _, x := range p {
		out = append(out, x.Path+" "+x.Code)
	}
	return out
}

func TestAutomationProblems(t *testing.T) {
	deep := `{"type":"if","conditions":[{"type":"state","entity":"switch.a","is":"on"}],"then":` + delay + `}`
	for range 3 {
		deep = `{"type":"if","conditions":[{"type":"state","entity":"switch.a","is":"on"}],"then":[` + deep + `]}`
	}
	many := strings.Repeat(`{"type":"if","conditions":[{"type":"state","entity":"switch.a","is":"on"}],"then":`+
		`[{"type":"delay","duration":"1s"},{"type":"delay","duration":"1s"},{"type":"delay","duration":"1s"},{"type":"delay","duration":"1s"}]},`, 25)
	for name, tc := range map[string]struct {
		doc  string
		want []string
	}{
		"not an object":     {`[]`, []string{" type"}},
		"missing":           {`{}`, []string{"/version required", "/name required", "/triggers required", "/actions required"}},
		"version":           {`{"version":2,"name":"x","triggers":` + timeTrig + `,"actions":` + delay + `}`, []string{"/version enum"}},
		"template":          {`{"version":1,"name":"x","template":1,"triggers":` + timeTrig + `,"actions":` + delay + `}`, []string{"/template reserved"}},
		"null":              {`{"version":1,"name":null,"triggers":` + timeTrig + `,"actions":` + delay + `}`, []string{"/name type"}},
		"mode":              {`{"version":1,"name":"x","mode":"queued","triggers":` + timeTrig + `,"actions":` + delay + `}`, []string{"/mode enum"}},
		"unknown entity":    {doc(`[{"type":"state","entity":"switch.zz"}]`, "", delay), []string{"/triggers/0/entity entity_not_found"}},
		"bad entity id":     {doc(`[{"type":"state","entity":"Switch"}]`, "", delay), []string{"/triggers/0/entity pattern"}},
		"event on a switch": {doc(`[{"type":"event","entity":"switch.a"}]`, "", delay), []string{"/triggers/0/entity domain"}},
		"bounds":            {doc(`[{"type":"numeric","entity":"sensor.t","above":5,"below":5}]`, "", delay), []string{"/triggers/0/below range"}},
		"no bounds":         {doc(`[{"type":"numeric","entity":"sensor.t"}]`, "", delay), []string{"/triggers/0/above required"}},
		"for too long":      {doc(`[{"type":"state","entity":"switch.a","for":"25h"}]`, "", delay), []string{"/triggers/0/for range"}},
		"offset":            {doc(`[{"type":"sun","event":"sunset","offset":"-7h"}]`, "", delay), []string{"/triggers/0/offset range"}},
		"weekdays":          {doc(`[{"type":"time","at":"07:00","weekdays":["mon","mon","xyz"]}]`, "", delay), []string{"/triggers/0/weekdays/1 unique", "/triggers/0/weekdays/2 enum"}},
		"unknown type":      {doc(`[{"type":"webhook","id":1}]`, "", delay), []string{"/triggers/0/type enum"}},
		"values":            {doc(`[{"type":"state","entity":"switch.a","to":["on","on",""]}]`, "", delay), []string{"/triggers/0/to/1 unique", "/triggers/0/to/2 length"}},
		"values type":       {doc(`[{"type":"state","entity":"switch.a","to":5}]`, "", delay), []string{"/triggers/0/to type"}},
		"condition time":    {doc(timeTrig, `[{"type":"time"}]`, delay), []string{"/conditions/0/after required"}},
		"condition sun":     {doc(timeTrig, `[{"type":"sun","after_offset":"1h","before":"sunrise"}]`, delay), []string{"/conditions/0/after required"}},
		"sun nothing":       {doc(timeTrig, `[{"type":"sun"}]`, delay), []string{"/conditions/0/after required"}},
		"group":             {doc(timeTrig, `[{"type":"and","conditions":[]}]`, delay), []string{"/conditions/0/conditions items"}},
		"deep":              {doc(timeTrig, "", `[`+deep+`]`), []string{"/actions/0/then/0/then/0/then/0 max_depth"}},
		"too many":          {doc(timeTrig, "", `[`+strings.TrimSuffix(many, ",")+`]`), []string{"/actions max_actions"}},
		"command":           {doc(timeTrig, "", `[{"type":"command","entity":"switch.a","command":"bad"}]`), []string{"/actions/0/params/x additional_property"}},
		"not supported":     {doc(timeTrig, "", `[{"type":"command","entity":"switch.a","command":"turn_on","params":{"unsupported":1}}]`), []string{"/actions/0/command not_supported"}},
		"scene":             {doc(timeTrig, "", `[{"type":"scene","scene":"scn_01JDZ8K3Q4R5S6T7V8W9X0Y1Z3"}]`), []string{"/actions/0/scene scene_not_found"}},
		"wait":              {doc(timeTrig, "", `[{"type":"wait","until":{"type":"state","entity":"switch.a","is":"on"},"on_timeout":"retry"}]`), []string{"/actions/0/timeout required", "/actions/0/on_timeout enum"}},
		"notify":            {doc(timeTrig, "", `[{"type":"notify","title":"","x":1}]`), []string{"/actions/0/title length", "/actions/0/x additional_property"}},
		"bool":              {doc(timeTrig, "", `[{"type":"notify","title":"x","continue_on_error":"yes"}]`), []string{"/actions/0/continue_on_error type"}},
		"params":            {doc(timeTrig, "", `[{"type":"command","entity":"switch.a","command":"turn_on","params":[1]}]`), []string{"/actions/0/params type"}},
		"number":            {doc(`[{"type":"numeric","entity":"sensor.t","above":"5"}]`, "", delay), []string{"/triggers/0/above type"}},
		"list":              {`{"version":1,"name":"x","triggers":{},"actions":` + delay + `}`, []string{"/triggers type"}},
	} {
		_, p := ParseAutomation(json.RawMessage(tc.doc), fakeChecker{})
		got := codes(p)
		for _, w := range tc.want {
			if !slices.Contains(got, w) {
				t.Errorf("%s: problems %v, want %q", name, got, w)
			}
		}
		if len(got) == 0 {
			t.Errorf("%s: no problems", name)
		}
	}
}

func TestAutomationModel(t *testing.T) {
	a, p := ParseAutomation(json.RawMessage(doc(
		`[{"type":"state","entity":"binary_sensor.door","from":"off","to":["on"],"for":"1m30s"},
		  {"type":"event","entity":"event.btn","event_type":"single"},
		  {"type":"time","at":"07:05","weekdays":["sat","sun"]},
		  {"type":"sun","event":"sunrise","offset":"-30m"},
		  {"type":"numeric","entity":"sensor.t","attribute":"x","below":18.5}]`,
		`[{"type":"not","conditions":[{"type":"time","after":"22:00","before":"06:00"}]},
		  {"type":"sun","after":"sunset","after_offset":"1h","before":"sunrise"}]`,
		`[{"type":"command","entity":"light.b","command":"turn_on","params":{"brightness_pct":5},"continue_on_error":true},
		  {"type":"scene","scene":"scn_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2"},
		  {"type":"wait","until":{"type":"state","entity":"switch.a","is":"on"},"timeout":"10m","on_timeout":"continue"},
		  {"type":"notify","title":"Hi","message":"{time}"},
		  {"type":"if","conditions":[{"type":"numeric","entity":"sensor.t","above":1}],"then":[{"type":"delay","duration":"2s"}],"else":[{"type":"command","entity":"timer.laundry","command":"start"}]}]`)),
		fakeChecker{})
	if len(p) > 0 {
		t.Fatal(p)
	}
	if !a.Enabled || a.Mode != ModeSingle || a.Triggers[0].For != 90*time.Second || !a.Triggers[0].To.Match("on") || a.Triggers[0].To.Match("off") {
		t.Fatalf("defaults and state = %+v", a)
	}
	if a.Triggers[2].At != (Clock{7, 5}) || !slices.Equal(a.Triggers[2].Weekdays, []time.Weekday{time.Saturday, time.Sunday}) {
		t.Fatalf("time = %+v", a.Triggers[2])
	}
	if a.Triggers[3].Offset != -30*time.Minute || *a.Triggers[4].Below != 18.5 || a.Triggers[4].Above != nil {
		t.Fatalf("sun/numeric = %+v %+v", a.Triggers[3], a.Triggers[4])
	}
	if c := a.Conditions[0].Conditions[0]; *c.After != (Clock{22, 0}) || a.Conditions[1].AfterOff != time.Hour || a.Conditions[1].SunBefore != "sunrise" {
		t.Fatalf("conditions = %+v", a.Conditions)
	}
	if x := a.Actions[2]; x.OnTimeout != "continue" || x.Timeout != 10*time.Minute || x.Until.Entity != "switch.a" {
		t.Fatalf("wait = %+v", x)
	}
	if !a.Actions[0].ContinueOnError || a.Actions[4].Else[0].Entity != "timer.laundry" {
		t.Fatalf("actions = %+v", a.Actions)
	}
	ents := a.Entities()
	if ents["timer.laundry"] != "/actions/4/else/0/entity" || ents["switch.a"] != "/actions/2/until/entity" || len(ents) != 6 {
		t.Fatalf("entities = %v", ents)
	}
	if s := a.Scenes(); s["scn_01JDZ8K3Q4R5S6T7V8W9X0Y1Z2"] != "/actions/1/scene" {
		t.Fatalf("scenes = %v", s)
	}
	if v := (Values(nil)); !v.Match("x") || v.Names("x") {
		t.Fatal("nil values")
	}
}

func TestSceneAndHelper(t *testing.T) {
	s, p := ParseScene(json.RawMessage(`{"version":1,"name":"Evening","targets":[{"entity":"light.b","command":"turn_on","params":{"brightness_pct":30}}]}`), fakeChecker{})
	if len(p) > 0 || s.Targets[0].Params["brightness_pct"] != 30.0 {
		t.Fatalf("scene = %+v %v", s, p)
	}
	if _, p := ParseScene(json.RawMessage(`{"version":1,"name":"x","targets":[{"entity":"light.zz","command":"turn_on","extra":1}, 5]}`), fakeChecker{}); !slices.Equal(codes(p),
		[]string{"/targets/0/entity entity_not_found", "/targets/0/extra additional_property", "/targets/1 type"}) {
		t.Fatalf("scene problems = %v", codes(p))
	}
	if _, p := ParseScene(json.RawMessage(`"x"`), fakeChecker{}); len(p) != 1 {
		t.Fatal(p)
	}

	h, p := ParseHelper(json.RawMessage(`{"version":1,"type":"timer","name":"Laundry","slug":"laundry","default_duration":"1h30m","restore":false}`))
	if len(p) > 0 || h.EntityID() != "timer.laundry" || h.DefaultDuration != 90*time.Minute || h.Restore {
		t.Fatalf("timer = %+v %v", h, p)
	}
	h, p = ParseHelper(json.RawMessage(`{"version":1,"type":"toggle","name":"Guest","slug":"guest"}`))
	if len(p) > 0 || h.Initial != "restore" {
		t.Fatalf("toggle = %+v %v", h, p)
	}
	for in, want := range map[string]string{
		`{"version":1,"type":"toggle","name":"G","slug":"Guest Mode"}`:                "/slug pattern",
		`{"version":1,"type":"toggle","name":"G","slug":"g","initial":"maybe"}`:       "/initial enum",
		`{"version":1,"type":"timer","name":"G","slug":"g"}`:                          "/default_duration required",
		`{"version":1,"type":"counter","name":"G","slug":"g","step":1}`:               "/type enum",
		`{"version":1,"type":"toggle","name":"G","slug":"g","default_duration":"1s"}`: "/default_duration additional_property",
		`[]`: " type",
	} {
		if _, p := ParseHelper(json.RawMessage(in)); !slices.Contains(codes(p), want) {
			t.Errorf("%s: %v, want %s", in, codes(p), want)
		}
	}
}

func TestParseDuration(t *testing.T) {
	for in, want := range map[string]time.Duration{"90s": 90 * time.Second, "1h30m": 90 * time.Minute, "-30m": -30 * time.Minute, "0s": 0} {
		if d, ok := ParseDuration(in, true); !ok || d != want {
			t.Errorf("%s = %v %v", in, d, ok)
		}
	}
	for _, in := range []string{"", "h", "1m1h", "5 minutes", "-1s", "1.5h", "99999999999999999h"} {
		if _, ok := ParseDuration(in, false); ok {
			t.Errorf("%s parsed", in)
		}
	}
	shape := ShapeOnly(func(_, _ string, _ map[string]any) *Problem { return nil })
	if d, _, ok := shape.Entity("light.x"); d != "light" || !ok || !shape.Scene("scn_x") || shape.Command("light", "x", nil, nil) != nil {
		t.Fatal("shape-only checker")
	}
}

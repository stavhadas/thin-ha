package automation

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

func TestStateTrigger(t *testing.T) {
	r := start(t)
	r.report(devA, "switch", "off", nil)
	id := r.create(`{"version":1,"name":"A to B","triggers":[{"type":"state","entity":"` + swA + `","to":"on"}],
		"actions":[{"type":"command","entity":"` + swB + `","command":"turn_on"}]}`)

	r.report(devA, "switch", "on", nil)
	tr := r.trace()
	if tr.Result != ResultCompleted || tr.Trigger["from"] != "off" || tr.Trigger["to"] != "on" || tr.ChangedAt.IsZero() ||
		len(tr.Steps) != 1 || tr.Steps[0].Path != "actions/0" || tr.Steps[0].Result != "ok" {
		t.Fatalf("trace = %+v", tr)
	}
	if got := r.commands(); !slices.Equal(got, []string{cmd(devB, "turn_on")}) {
		t.Fatalf("commands = %v", got)
	}
	// The trace is saved and shows on the record.
	raw, ok := r.svc.AutomationTrace(id)
	var saved map[string]any
	if !ok || json.Unmarshal(raw, &saved) != nil || saved["result"] != ResultCompleted || saved["automation_id"] != id {
		t.Fatalf("saved trace = %s", raw)
	}
	if a, _ := r.svc.Automation(id); a.LastResult != ResultCompleted || a.LastRunAt.IsZero() || a.Running {
		t.Fatalf("record = %+v", a)
	}

	// An attribute-only report and a repeat do nothing; off doesn't match.
	r.report(devA, "switch", "on", map[string]any{"linkquality": 3.0})
	r.report(devA, "switch", "off", nil)
	r.noTrace()

	// Coming back online already on doesn't fire (§3.1).
	r.setAvailable(devA, false)
	r.report(devA, "switch", "on", nil)
	r.setAvailable(devA, true)
	r.noTrace()
}

func TestUnavailableTrigger(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	r.create(`{"version":1,"name":"Gone","triggers":[{"type":"state","entity":"` + door + `","to":"unavailable"}],
		"actions":[{"type":"notify","title":"{trigger.entity_name} is {trigger.state}","message":"at {time} on {date} by {automation.name} {unknown}"}]}`)
	r.setAvailable(devDoor, false)
	if tr := r.trace(); tr.Result != ResultCompleted {
		t.Fatalf("trace = %+v", tr)
	}
	page, err := r.svc.Notifications(r.ctx, false, 10, "")
	if err != nil || len(page.Items) != 1 {
		t.Fatalf("inbox = %+v, %v", page, err)
	}
	n := page.Items[0]
	if !strings.HasSuffix(n.Title, " is unavailable") || n.Message != "at 06:00 on 2027-04-05 by Gone {unknown}" || n.Source.Kind != "automation" {
		t.Fatalf("notification = %+v", n)
	}
}

func TestForAndConditions(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	r.report(devA, "switch", "on", nil)
	r.create(`{"version":1,"name":"Door left open","triggers":[{"type":"state","entity":"` + door + `","to":"on","for":"30s"}],
		"conditions":[{"type":"state","entity":"` + swA + `","is":"on"}],
		"actions":[{"type":"command","entity":"` + bulb + `","command":"turn_on","params":{"brightness_pct":50}}]}`)

	// Closed again within 30 s: cancelled.
	r.report(devDoor, "contact", "on", nil)
	r.clk.Advance(20 * time.Second)
	r.report(devDoor, "contact", "off", nil)
	r.clk.Advance(time.Minute)
	r.noTrace()

	// Held 30 s: fires once, with the trigger time at the end of the period.
	r.report(devDoor, "contact", "on", nil)
	opened := r.clk.Now()
	r.clk.Advance(30 * time.Second)
	tr := r.trace()
	if tr.Result != ResultCompleted || !tr.Trigger["at"].(time.Time).Equal(opened.Add(30*time.Second)) ||
		len(tr.Conditions) != 1 || !tr.Conditions[0].Result {
		t.Fatalf("trace = %+v", tr)
	}
	r.clk.Advance(time.Minute)
	r.noTrace()

	// A failing condition.
	r.report(devDoor, "contact", "off", nil)
	r.report(devA, "switch", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	r.clk.Advance(30 * time.Second)
	tr = r.trace()
	if tr.Result != ResultConditionsFailed || tr.Conditions[0].Reason != "it is off" || len(tr.Steps) != 0 {
		t.Fatalf("trace = %+v", tr)
	}
	if got := r.commands(); !slices.Equal(got, []string{cmd(devBulb, "turn_on")}) {
		t.Fatalf("commands = %v", got)
	}
}

func TestNumericTrigger(t *testing.T) {
	r := start(t)
	r.report(devTemp, "temperature", 17.0, nil)
	r.create(`{"version":1,"name":"Cold","triggers":[{"type":"numeric","entity":"` + temp + `","below":18.5}],
		"actions":[{"type":"command","entity":"` + swA + `","command":"turn_on"}]}`)

	r.report(devTemp, "temperature", 16.0, nil) // already inside when loaded: no fire
	r.report(devTemp, "temperature", 19.0, nil) // leaves: re-armed
	r.noTrace()
	r.report(devTemp, "temperature", 18.0, nil) // crosses in
	if tr := r.trace(); tr.Result != ResultCompleted || tr.Trigger["to"] != "18" {
		t.Fatalf("trace = %+v", tr)
	}
	r.report(devTemp, "temperature", 17.5, nil) // stays inside
	r.noTrace()

	// Back from unavailable inside the range: no fire (§3.5).
	r.report(devTemp, "temperature", 20.0, nil)
	r.setAvailable(devTemp, false)
	r.report(devTemp, "temperature", 17.0, nil)
	r.setAvailable(devTemp, true)
	r.noTrace()
	r.report(devTemp, "temperature", 21.0, nil)
	r.report(devTemp, "temperature", 15.0, nil)
	r.trace()
}

func TestEventTriggers(t *testing.T) {
	r := start(t)
	r.press("1_double") // a first press, before the automation exists
	if _, err := r.svc.CreateHelper(r.ctx, json.RawMessage(`{"version":1,"type":"timer","name":"Tea","slug":"tea","default_duration":"3m"}`)); err != nil {
		t.Fatal(err)
	}
	r.create(`{"version":1,"name":"Button","triggers":[{"type":"event","entity":"` + button + `","event_type":"1_single"}],
		"actions":[{"type":"command","entity":"` + swA + `","command":"toggle"}]}`)
	r.create(`{"version":1,"name":"Tea","triggers":[{"type":"event","entity":"timer.tea","event_type":"finished"}],
		"actions":[{"type":"notify","title":"Tea is ready"}]}`)

	r.press("1_double")
	r.noTrace()
	r.press("1_single")
	if tr := r.trace(); tr.Result != ResultCompleted || tr.Trigger["event_type"] != "1_single" {
		t.Fatalf("trace = %+v", tr)
	}
	if got := r.commands(); !slices.Equal(got, []string{cmd(devA, "toggle")}) {
		t.Fatalf("commands = %v", got)
	}
	// A button that comes back online doesn't press.
	r.setAvailable(devBtn, false)
	r.setAvailable(devBtn, true)
	r.noTrace()

	if _, err := r.svc.Command(r.ctx, "timer.tea", "start", nil); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(3 * time.Minute)
	if tr := r.trace(); tr.Result != ResultCompleted || tr.Trigger["entity"] != "timer.tea" {
		t.Fatalf("timer trace = %+v", tr)
	}
	if _, err := r.svc.Command(r.ctx, "timer.tea", "start", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Command(r.ctx, "timer.tea", "cancel", nil); err != nil {
		t.Fatal(err)
	}
	r.noTrace() // cancelled is another event type
}

func TestTimeAndSunTriggers(t *testing.T) {
	r := start(t) // Monday 06:00 UTC
	r.create(`{"version":1,"name":"Weekday","triggers":[{"type":"time","at":"07:30","weekdays":["mon","tue","wed","thu","fri"]}],
		"actions":[{"type":"command","entity":"` + swA + `","command":"turn_on"}]}`)
	r.clk.Advance(90 * time.Minute)
	tr := r.trace()
	if tr.Trigger["type"] != "time" || !tr.Trigger["at"].(time.Time).Equal(epoch.Add(90*time.Minute)) {
		t.Fatalf("trace = %+v", tr)
	}
	// Tuesday to Friday fire, Saturday and Sunday don't.
	n := 0
	for range 6 * 24 {
		r.clk.Advance(time.Hour)
		select {
		case <-r.traces:
			n++
		case <-time.After(20 * time.Millisecond): //nolint:forbidigo // real-time wait for the engine goroutine
		}
	}
	if n != 4 {
		t.Fatalf("fired %d times in the rest of the week, want 4", n)
	}

	// Sunset in Berlin, 30 minutes early.
	r.create(`{"version":1,"name":"Dusk","triggers":[{"type":"sun","event":"sunset","offset":"-30m"}],
		"actions":[{"type":"command","entity":"` + swB + `","command":"turn_on"}]}`)
	r.clk.Advance(24 * time.Hour)
	var sun []Trace
	for {
		select {
		case tr := <-r.traces:
			if tr.Trigger["type"] == "sun" {
				sun = append(sun, tr)
			}
			continue
		case <-time.After(50 * time.Millisecond): //nolint:forbidigo // real-time wait for the engine goroutine
		}
		break
	}
	if len(sun) != 1 || sun[0].Trigger["event"] != "sunset" {
		t.Fatalf("sun runs = %+v", sun)
	}
	at := sun[0].Trigger["at"].(time.Time)
	if at.Hour() < 16 || at.Hour() > 18 {
		t.Fatalf("sunset-30m at %v", at)
	}
	// Without a location, sun triggers wait for one.
	r.place.Has = false
	r.eng.Reschedule()
	r.clk.Advance(48 * time.Hour)
	for {
		select {
		case tr := <-r.traces:
			if tr.Trigger["type"] == "sun" {
				t.Fatalf("sun fired without a location: %+v", tr)
			}
			continue
		case <-time.After(50 * time.Millisecond): //nolint:forbidigo // real-time wait for the engine goroutine
		}
		break
	}
}

func TestDelayAndModes(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	single := r.create(`{"version":1,"name":"Single","triggers":[{"type":"state","entity":"` + door + `","to":"on"}],
		"actions":[{"type":"command","entity":"` + swA + `","command":"turn_on"},{"type":"delay","duration":"10m"},
		{"type":"command","entity":"` + swA + `","command":"turn_off"}]}`)
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	if !r.eng.Running(single) {
		t.Fatal("not running")
	}
	if _, err := r.svc.RunAutomation(r.ctx, single, false); service.CodeOf(err) != service.CodeAlreadyRunning {
		t.Fatalf("manual run while running = %v", err)
	}
	r.report(devDoor, "contact", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	if tr := r.trace(); tr.Result != ResultSkipped {
		t.Fatalf("second trigger = %+v", tr)
	}
	r.clk.Advance(10 * time.Minute)
	tr := r.trace()
	if d := tr.Steps[1].FinishedAt.Sub(tr.Steps[1].StartedAt); tr.Result != ResultCompleted || len(tr.Steps) != 3 ||
		tr.Steps[1].Type != "delay" || d < 10*time.Minute || d > 10*time.Minute+time.Second {
		t.Fatalf("trace = %+v", tr)
	}
	if got := r.commands(); !slices.Equal(got, []string{cmd(devA, "turn_on"), cmd(devA, "turn_off")}) {
		t.Fatalf("commands = %v", got)
	}
	if rows, _ := r.db.PendingTimers(r.ctx); len(rows) != 0 {
		t.Fatalf("timers left: %+v", rows)
	}

	// restart: a new trigger cancels the run in progress.
	restart := r.create(`{"version":1,"name":"Motion light","mode":"restart","triggers":[{"type":"state","entity":"` + swB + `","to":"on"}],
		"actions":[{"type":"delay","duration":"5m"},{"type":"command","entity":"` + bulb + `","command":"turn_off"}]}`)
	r.report(devB, "switch", "off", nil)
	r.report(devB, "switch", "on", nil)
	r.waiting()
	r.clk.Advance(4 * time.Minute)
	r.report(devB, "switch", "off", nil)
	r.report(devB, "switch", "on", nil)
	if tr := r.trace(); tr.Result != ResultCancelled {
		t.Fatalf("cancelled = %+v", tr)
	}
	r.waiting()
	r.clk.Advance(4 * time.Minute)
	r.noTrace()
	r.clk.Advance(time.Minute)
	if tr := r.trace(); tr.Result != ResultCompleted {
		t.Fatalf("restarted = %+v", tr)
	}

	// Deleting an automation cancels its run.
	r.report(devB, "switch", "off", nil)
	r.report(devB, "switch", "on", nil)
	r.waiting()
	if err := r.svc.DeleteAutomation(r.ctx, restart); err != nil {
		t.Fatal(err)
	}
	if tr := r.trace(); tr.Result != ResultDeleted {
		t.Fatalf("deleted = %+v", tr)
	}
	r.waitFor(func() bool { rows, _ := r.db.PendingTimers(r.ctx); return len(rows) == 0 })
}

func TestWaitIfSceneErrors(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	r.report(devA, "switch", "off", nil)
	sc, err := r.svc.CreateScene(r.ctx, json.RawMessage(`{"version":1,"name":"Lights","targets":[{"entity":"`+bulb+`","command":"turn_on"},{"entity":"`+swB+`","command":"turn_on"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	r.create(`{"version":1,"name":"Waiter","triggers":[{"type":"state","entity":"` + door + `","to":"on"}],
		"actions":[
		 {"type":"wait","until":{"type":"state","entity":"` + swA + `","is":"on"},"timeout":"1m","on_timeout":"continue"},
		 {"type":"if","conditions":[{"type":"state","entity":"` + swA + `","is":"on"}],
		  "then":[{"type":"scene","scene":"` + sc.ID + `"}],
		  "else":[{"type":"command","entity":"` + swB + `","command":"turn_off"}]},
		 {"type":"wait","until":{"type":"state","entity":"` + door + `","is":"off"},"timeout":"1m"},
		 {"type":"command","entity":"` + bulb + `","command":"turn_off"}]}`)

	// The first wait ends when A turns on; the then branch applies the scene,
	// whose bulb target fails but the run stops only at the end of it; the
	// second wait times out and stops the run.
	r.ad.mu.Lock()
	r.ad.failOn = devBulb
	r.ad.mu.Unlock()
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.report(devA, "switch", "on", nil)
	tr := r.trace()
	if tr.Result != ResultStoppedOnError {
		t.Fatalf("trace = %+v", tr)
	}
	var got []string
	for _, s := range tr.Steps {
		got = append(got, s.Path+" "+s.Type+" "+s.Result)
	}
	want := []string{"actions/0 wait ok", "actions/1 if then", "actions/1/then/0 scene entity_unavailable"}
	if !slices.Equal(got, want) {
		t.Fatalf("steps = %v", got)
	}

	// continue_on_error and a timed out wait that stops.
	r.ad.mu.Lock()
	r.ad.failOn = ""
	r.ad.mu.Unlock()
	r.report(devA, "switch", "off", nil)
	r.report(devDoor, "contact", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.clk.Advance(time.Minute) // A stays off: the first wait times out and continues
	r.waiting()
	r.clk.Advance(time.Minute)
	tr = r.trace()
	got = nil
	for _, s := range tr.Steps {
		got = append(got, s.Path+" "+s.Result)
	}
	want = []string{"actions/0 timeout", "actions/1 else", "actions/1/else/0 ok", "actions/2 timeout"}
	if tr.Result != ResultWaitTimeout || !slices.Equal(got, want) {
		t.Fatalf("trace = %s %v", tr.Result, got)
	}
}

func TestLoopProtection(t *testing.T) {
	r := start(t)
	r.report(devA, "switch", "off", nil)
	id := r.create(`{"version":1,"name":"Flapper","triggers":[{"type":"state","entity":"` + swA + `"}],
		"actions":[{"type":"command","entity":"` + swB + `","command":"toggle"}]}`)
	for i := range 21 {
		r.report(devA, "switch", map[bool]string{true: "on", false: "off"}[i%2 == 0], nil)
		if i < 20 {
			r.trace()
		}
	}
	if tr := r.trace(); tr.Result != ResultDisabledByLoops {
		t.Fatalf("trace = %+v", tr)
	}
	r.waitFor(func() bool { a, _ := r.svc.Automation(id); return !a.Doc.Enabled })
	r.waitFor(func() bool { p, _ := r.svc.Notifications(r.ctx, true, 10, ""); return p.Unread == 1 })
	r.report(devA, "switch", "off", nil)
	r.noTrace()
	// A manual run still works on a disabled automation.
	if _, err := r.svc.RunAutomation(r.ctx, id, false); err != nil {
		t.Fatal(err)
	}
	if tr := r.trace(); tr.Result != ResultCompleted || tr.Trigger["type"] != "manual" {
		t.Fatalf("manual = %+v", tr)
	}
}

func TestManualRun(t *testing.T) {
	r := start(t)
	r.report(devA, "switch", "off", nil)
	id := r.create(`{"version":1,"name":"Manual","triggers":[{"type":"time","at":"23:00"}],
		"conditions":[{"type":"state","entity":"` + swA + `","is":"on"}],
		"actions":[{"type":"notify","title":"{trigger.state}{trigger.entity_name}ran at {time}"}]}`)
	if _, err := r.svc.RunAutomation(r.ctx, id, true); err != nil {
		t.Fatal(err)
	}
	if tr := r.trace(); tr.Result != ResultConditionsFailed {
		t.Fatalf("checked = %+v", tr)
	}
	runID, err := r.svc.RunAutomation(r.ctx, id, false)
	if err != nil || len(runID) != 26 {
		t.Fatalf("run = %q, %v", runID, err)
	}
	if tr := r.trace(); tr.Result != ResultCompleted || tr.RunID != runID {
		t.Fatalf("unchecked = %+v", tr)
	}
	p, _ := r.svc.Notifications(r.ctx, false, 1, "")
	if p.Items[0].Title != "ran at 06:00" {
		t.Fatalf("title = %q", p.Items[0].Title)
	}
	if _, err := r.svc.RunAutomation(r.ctx, "aut_nope", false); service.CodeOf(err) != service.CodeNotFound {
		t.Fatalf("unknown = %v", err)
	}
}

func TestConditions(t *testing.T) {
	berlin, _ := time.LoadLocation("Europe/Berlin")
	place := scheduler.Place{Loc: berlin, Lat: 52.52, Lon: 13.405, Has: true}
	e := New(Options{Clock: clock.NewFake(epoch), Place: func() scheduler.Place { return place }})
	changed := epoch.Add(-time.Minute)
	e.last = map[string]state.State{
		swA:  {EntityID: swA, State: "on", Available: true, LastChanged: changed, Attributes: map[string]any{}},
		temp: {EntityID: temp, State: 21.5, Available: true, LastChanged: changed, Attributes: map[string]any{}},
		bulb: {EntityID: bulb, State: "on", Available: true, LastChanged: changed, Attributes: map[string]any{"brightness_pct": 40.0}},
		door: {EntityID: door, State: state.Unavailable, Available: false, LastChanged: changed, Attributes: map[string]any{}},
	}
	clk := func(h, m int) *rules.Clock { return &rules.Clock{Hour: h, Minute: m} }
	f := func(v float64) *float64 { return &v }
	// Monday 2027-04-05: 06:00 UTC is 08:00 in Berlin; sunrise ≈ 06:40, sunset ≈ 19:50 local.
	mon8 := epoch
	mon23 := time.Date(2027, 4, 5, 21, 30, 0, 0, time.UTC) // 23:30 local
	tue1 := time.Date(2027, 4, 5, 23, 0, 0, 0, time.UTC)   // Tuesday 01:00 local
	for name, tc := range map[string]struct {
		c    rules.Condition
		now  time.Time
		want bool
	}{
		"state":              {rules.Condition{Type: "state", Entity: swA, Is: rules.Values{"on"}}, mon8, true},
		"state other":        {rules.Condition{Type: "state", Entity: swA, Is: rules.Values{"off"}}, mon8, false},
		"state for":          {rules.Condition{Type: "state", Entity: swA, Is: rules.Values{"on"}, For: 30 * time.Second}, mon8, true},
		"state for too long": {rules.Condition{Type: "state", Entity: swA, Is: rules.Values{"on"}, For: 2 * time.Minute}, mon8, false},
		"unavailable":        {rules.Condition{Type: "state", Entity: door, Is: rules.Values{"off", "on"}}, mon8, false},
		"names unavailable":  {rules.Condition{Type: "state", Entity: door, Is: rules.Values{"unavailable"}}, mon8, true},
		"missing entity":     {rules.Condition{Type: "state", Entity: "switch.gone", Is: rules.Values{"on"}}, mon8, false},
		"attribute":          {rules.Condition{Type: "state", Entity: bulb, Attribute: "brightness_pct", Is: rules.Values{"40"}}, mon8, true},
		"numeric":            {rules.Condition{Type: "numeric", Entity: temp, Above: f(20), Below: f(22)}, mon8, true},
		"numeric bound":      {rules.Condition{Type: "numeric", Entity: temp, Above: f(21.5)}, mon8, false},
		"numeric attr":       {rules.Condition{Type: "numeric", Entity: bulb, Attribute: "brightness_pct", Below: f(50)}, mon8, true},
		"numeric not number": {rules.Condition{Type: "numeric", Entity: swA, Below: f(50)}, mon8, false},
		"numeric missing":    {rules.Condition{Type: "numeric", Entity: "sensor.gone", Below: f(50)}, mon8, false},
		"time window":        {rules.Condition{Type: "time", After: clk(7, 0), Before: clk(9, 0)}, mon8, true},
		"time before only":   {rules.Condition{Type: "time", Before: clk(8, 0)}, mon8, false},
		"night at 23:30":     {rules.Condition{Type: "time", After: clk(22, 0), Before: clk(6, 0)}, mon23, true},
		"night at 08:00":     {rules.Condition{Type: "time", After: clk(22, 0), Before: clk(6, 0)}, mon8, false},
		// Tuesday 01:00 belongs to Monday's window.
		"night weekday": {rules.Condition{Type: "time", After: clk(22, 0), Before: clk(6, 0), Weekdays: []time.Weekday{time.Monday}}, tue1, true},
		"night not tue": {rules.Condition{Type: "time", After: clk(22, 0), Before: clk(6, 0), Weekdays: []time.Weekday{time.Tuesday}}, tue1, false},
		"weekday":       {rules.Condition{Type: "time", Weekdays: []time.Weekday{time.Monday}}, mon8, true},
		"dark at 23:30": {rules.Condition{Type: "sun", SunAfter: "sunset", SunBefore: "sunrise"}, mon23, true},
		"dark at 08:00": {rules.Condition{Type: "sun", SunAfter: "sunset", SunBefore: "sunrise"}, mon8, false},
		"after sunrise": {rules.Condition{Type: "sun", SunAfter: "sunrise", AfterOff: time.Hour}, mon8, true},
		"before sunset": {rules.Condition{Type: "sun", SunBefore: "sunset", BeforeOff: -time.Hour}, mon23, false},
		"daytime":       {rules.Condition{Type: "sun", SunAfter: "sunrise", SunBefore: "sunset"}, mon8, true},
		"and": {rules.Condition{Type: "and", Conditions: []rules.Condition{
			{Type: "state", Entity: swA, Is: rules.Values{"on"}}, {Type: "numeric", Entity: temp, Above: f(30)}}}, mon8, false},
		"or": {rules.Condition{Type: "or", Conditions: []rules.Condition{
			{Type: "state", Entity: swA, Is: rules.Values{"off"}}, {Type: "numeric", Entity: temp, Above: f(20)}}}, mon8, true},
		"or none": {rules.Condition{Type: "or", Conditions: []rules.Condition{{Type: "state", Entity: swA, Is: rules.Values{"off"}}}}, mon8, false},
		"not":     {rules.Condition{Type: "not", Conditions: []rules.Condition{{Type: "state", Entity: swA, Is: rules.Values{"off"}}}}, mon8, true},
		"not one": {rules.Condition{Type: "not", Conditions: []rules.Condition{{Type: "state", Entity: swA, Is: rules.Values{"on"}}}}, mon8, false},
		"unknown": {rules.Condition{Type: "magic"}, mon8, false},
	} {
		if got, reason := e.condLocked(tc.c, tc.now); got != tc.want {
			t.Errorf("%s = %v (%s), want %v", name, got, reason, tc.want)
		}
	}
	place.Has = false
	if ok, _ := e.condLocked(rules.Condition{Type: "sun", SunAfter: "sunrise"}, mon8); ok {
		t.Error("sun condition without a location")
	}
	place = scheduler.Place{Loc: time.UTC, Lat: 78.2, Lon: 15.6, Has: true} // Svalbard in June: no sunset
	if ok, _ := e.condLocked(rules.Condition{Type: "sun", SunAfter: "sunrise"}, time.Date(2027, 6, 21, 12, 0, 0, 0, time.UTC)); ok {
		t.Error("sun condition on a polar day")
	}
}

func TestRestartResume(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	r.report(devA, "switch", "off", nil)
	r.create(`{"version":1,"name":"Ten minutes","triggers":[{"type":"state","entity":"` + door + `","to":"on"}],
		"actions":[{"type":"if","conditions":[{"type":"state","entity":"` + door + `","is":"on"}],
		 "then":[{"type":"delay","duration":"10m"},{"type":"command","entity":"` + swB + `","command":"turn_off"}]}]}`)
	r.create(`{"version":1,"name":"Held","triggers":[{"type":"state","entity":"` + swA + `","to":"on","for":"20m"}],
		"actions":[{"type":"command","entity":"` + bulb + `","command":"turn_off"}]}`)
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.report(devA, "switch", "on", nil)
	r.clk.Advance(2 * time.Minute)

	// Restart: both timers are saved and continue.
	r.stopEng()
	if rows, _ := r.db.PendingTimers(r.ctx); len(rows) != 2 {
		t.Fatalf("saved = %+v", rows)
	}
	r.noTrace()
	r.clk.Jump(time.Minute) // the core was down for a minute
	r.startEngine()
	r.waiting()
	r.clk.Advance(7 * time.Minute)
	tr := r.trace()
	if tr.Result != ResultCompleted || !slices.Equal(tr.Notes, []string{"resumed_after_restart"}) ||
		len(tr.Steps) != 3 || tr.Steps[0].Path != "actions/0" || tr.Steps[2].Path != "actions/0/then/1" {
		t.Fatalf("resumed = %+v", tr)
	}
	r.clk.Advance(10 * time.Minute)
	if tr := r.trace(); tr.Trigger["entity"] != swA {
		t.Fatalf("for = %+v", tr)
	}
	if got := r.commands(); !slices.Equal(got, []string{cmd(devB, "turn_off"), cmd(devBulb, "turn_off")}) {
		t.Fatalf("commands = %v", got)
	}

	// Down past the deadline by more than 5 minutes: dropped.
	r.report(devDoor, "contact", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.stopEng()
	r.clk.Jump(16 * time.Minute)
	r.startEngine()
	if tr := r.trace(); tr.Result != ResultDropped {
		t.Fatalf("dropped = %+v", tr)
	}
	r.waitFor(func() bool { rows, _ := r.db.PendingTimers(r.ctx); return len(rows) == 0 })

	// Down past the deadline by less: it fires at once.
	r.report(devDoor, "contact", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.stopEng()
	r.clk.Jump(13 * time.Minute)
	r.startEngine()
	if tr := r.trace(); tr.Result != ResultCompleted {
		t.Fatalf("late = %+v", tr)
	}

	// A for timer whose value changed while down is dropped.
	r.report(devA, "switch", "off", nil)
	r.report(devA, "switch", "on", nil)
	r.stopEng()
	r.report(devA, "switch", "off", nil)
	r.startEngine()
	r.clk.Advance(30 * time.Minute)
	r.noTrace()
}

// armed waits until n timers are pending on the fake clock, so that a run
// has seen the last report before the clock moves.
func (r *rig) armed(n int) {
	r.t.Helper()
	r.waitFor(func() bool { return r.clk.Pending() == n })
}

// TestWaitFor: a wait whose condition has a "for" ends when the time is up,
// though no state changes then (§5).
func TestWaitFor(t *testing.T) {
	closed := `{"type":"state","entity":"` + door + `","is":"off","for":"5m"}`
	for name, until := range map[string]string{
		"state":  closed,
		"nested": `{"type":"and","conditions":[{"type":"or","conditions":[` + closed + `]},{"type":"state","entity":"` + door + `","is":"off","for":"1m"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := start(t)
			r.report(devDoor, "contact", "off", nil)
			idle := r.clk.Pending()
			r.create(`{"version":1,"name":"Door light","mode":"restart","triggers":[{"type":"state","entity":"` + door + `","to":"on"}],
				"actions":[{"type":"wait","until":` + until + `,"timeout":"24h","on_timeout":"continue"},
				{"type":"command","entity":"` + swA + `","command":"turn_off"}]}`)
			r.report(devDoor, "contact", "on", nil)
			r.waiting()
			r.armed(idle + 1) // the timeout
			r.clk.Advance(time.Hour)
			r.noTrace() // still open

			r.report(devDoor, "contact", "off", nil)
			r.armed(idle + 2)
			r.clk.Advance(5*time.Minute - time.Second)
			r.noTrace()
			r.clk.Advance(time.Second)
			if tr := r.trace(); tr.Result != ResultCompleted || tr.Steps[0].Result != "ok" {
				t.Fatalf("trace = %+v", tr)
			}
			if got := r.commands(); !slices.Equal(got, []string{cmd(devA, "turn_off")}) {
				t.Fatalf("commands = %v", got)
			}

			// Restart of the core: the wait and its "for" go on.
			r.report(devDoor, "contact", "on", nil)
			r.waiting()
			r.report(devDoor, "contact", "off", nil)
			r.clk.Advance(2 * time.Minute)
			r.stopEng()
			r.noTrace()
			idle = r.clk.Pending()
			r.startEngine()
			r.waiting()
			r.armed(idle + 3) // the engine's own, the timeout and the "for"
			r.clk.Advance(2 * time.Minute)
			r.noTrace()
			r.clk.Advance(2 * time.Minute)
			if tr := r.trace(); tr.Result != ResultCompleted || !slices.Equal(tr.Notes, []string{"resumed_after_restart"}) {
				t.Fatalf("resumed = %+v", tr)
			}

			// Never closed: the timeout ends it.
			r.report(devDoor, "contact", "on", nil)
			r.waiting()
			r.clk.Advance(24 * time.Hour)
			if tr := r.trace(); tr.Result != ResultCompleted || tr.Steps[0].Result != "timeout" {
				t.Fatalf("timed out = %+v", tr)
			}
		})
	}
}

// TestDoorLight is the document the entity page saves for a door that
// controls a light (web/src/entity/door.ts).
func TestDoorLight(t *testing.T) {
	r := start(t)
	r.report(devDoor, "contact", "off", nil)
	r.report(devA, "switch", "off", nil)
	idle := r.clk.Pending()
	r.create(`{"version":1,"name":"Door light","mode":"restart",
		"triggers":[{"type":"state","entity":"` + door + `","to":"on"}],
		"conditions":[{"type":"state","entity":"` + swA + `","is":"off"}],
		"actions":[{"type":"command","entity":"` + swA + `","command":"turn_on"},
		{"type":"wait","until":{"type":"state","entity":"` + door + `","is":"off","for":"5m"},"timeout":"24h","on_timeout":"continue"},
		{"type":"command","entity":"` + swA + `","command":"turn_off"}]}`)
	expect := func(want ...string) {
		t.Helper()
		if got := r.commands(); !slices.Equal(got, want) {
			t.Fatalf("commands = %v, want %v", got, want)
		}
	}
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.report(devA, "switch", "on", nil)
	expect(cmd(devA, "turn_on"))

	// Reopened while the light stays on: the run goes on and the time restarts.
	r.report(devDoor, "contact", "off", nil)
	r.armed(idle + 2)
	r.clk.Advance(4 * time.Minute)
	r.report(devDoor, "contact", "on", nil)
	if tr := r.trace(); tr.Result != ResultConditionsFailed {
		t.Fatalf("reopened = %+v", tr)
	}
	r.armed(idle + 1)
	r.clk.Advance(10 * time.Minute)
	r.noTrace()
	r.report(devDoor, "contact", "off", nil)
	r.armed(idle + 2)
	r.clk.Advance(4 * time.Minute)
	r.noTrace()
	expect()
	r.clk.Advance(time.Minute)
	if tr := r.trace(); tr.Result != ResultCompleted {
		t.Fatalf("closed = %+v", tr)
	}
	expect(cmd(devA, "turn_off"))
	r.report(devA, "switch", "off", nil)

	// Turned off by hand, then reopened: it turns on again.
	r.report(devDoor, "contact", "on", nil)
	r.waiting()
	r.report(devA, "switch", "on", nil)
	r.report(devA, "switch", "off", nil)
	r.report(devDoor, "contact", "off", nil)
	r.report(devDoor, "contact", "on", nil)
	if tr := r.trace(); tr.Result != ResultCancelled {
		t.Fatalf("restarted = %+v", tr)
	}
	r.waiting()
	expect(cmd(devA, "turn_on"), cmd(devA, "turn_on"))
	r.report(devA, "switch", "on", nil)
	idle = r.clk.Pending() // timeouts of ended runs stay on the fake clock
	r.report(devDoor, "contact", "off", nil)
	r.armed(idle + 1)
	r.clk.Advance(5 * time.Minute)
	r.trace()
	expect(cmd(devA, "turn_off"))

	// Already on when the door opens (its off report never came): left alone.
	r.report(devDoor, "contact", "on", nil)
	if tr := r.trace(); tr.Result != ResultConditionsFailed {
		t.Fatalf("already on = %+v", tr)
	}
	r.report(devDoor, "contact", "off", nil)
	r.clk.Advance(time.Hour)
	r.noTrace()
	expect()
}

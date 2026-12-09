package automation

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

const (
	swA = "switch.0xa4c1380000000001_switch"
	swB = "switch.0xa4c1380000000002_switch"
	bad = "switch.0xa4c1380000000003_switch"
)

type call struct {
	entity, command string
	params          map[string]any
}

// fakeService is the state store plus a command recorder.
type fakeService struct {
	*state.Store
	mu    sync.Mutex
	calls []call
	subs  chan struct{}
}

func (f *fakeService) SubscribeAll(size int) *state.Sub {
	sub := f.Watch(size, nil)
	f.subs <- struct{}{}
	return sub
}
func (f *fakeService) States(ids []string) []state.State { return f.List(ids...) }
func (f *fakeService) Command(_ context.Context, entity, command string, params map[string]any) (service.Accepted, error) {
	f.mu.Lock()
	f.calls = append(f.calls, call{entity, command, params})
	f.mu.Unlock()
	if entity == bad {
		return service.Accepted{}, &service.Error{Code: service.CodeEntityUnavailable, Detail: "unavailable"}
	}
	return service.Accepted{}, nil
}

func (f *fakeService) commands() []call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]call(nil), f.calls...)
}

type rig struct {
	t      *testing.T
	clk    *clock.Fake
	svc    *fakeService
	eng    *Engine
	traces chan Trace
}

func start(t *testing.T, rulesJSON string) *rig {
	t.Helper()
	rules, errs, err := Parse([]byte(rulesJSON))
	if err != nil || len(errs) > 0 {
		t.Fatal(err, errs)
	}
	clk := clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC))
	svc := &fakeService{Store: state.New(clk, state.NewBus()), subs: make(chan struct{}, 10)}
	for _, id := range []string{swA, swB, bad} {
		svc.Ensure(id, true)
	}
	r := &rig{t: t, clk: clk, svc: svc, traces: make(chan Trace, 100)}
	r.eng = New(Options{Service: svc, Clock: clk, Rules: rules, OnTrace: func(tr Trace) { r.traces <- tr }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = r.eng.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	<-svc.subs // Run subscribes asynchronously
	return r
}

func (r *rig) trace() Trace {
	r.t.Helper()
	select {
	case tr := <-r.traces:
		return tr
	case <-time.After(2 * time.Second): //nolint:forbidigo // real-time wait for the engine goroutine
		r.t.Fatal("no trace")
		return Trace{}
	}
}

func (r *rig) none() {
	r.t.Helper()
	select {
	case tr := <-r.traces:
		r.t.Fatalf("unexpected run %+v", tr)
	case <-time.After(50 * time.Millisecond): //nolint:forbidigo // real-time wait for the engine goroutine
	}
}

const aToB = `[{"version":1,"name":"A to B","triggers":[{"type":"state","entity":"` + swA + `","to":"on"}],
 "actions":[{"type":"command","entity":"` + swB + `","command":"turn_on","params":{"brightness_pct":40}}]}]`

func TestStateTriggerRunsCommand(t *testing.T) {
	r := start(t, aToB)
	r.svc.Apply(swA, "off", nil)
	r.none() // unknown → off: from unknown is ignored, and to is on anyway
	r.svc.Apply(swA, "on", nil)
	tr := r.trace()
	if tr.Result != ResultCompleted || tr.From != "off" || tr.To != "on" || tr.Entity != swA || len(tr.Steps) != 1 || tr.Steps[0].Result != "ok" {
		t.Fatalf("trace = %+v", tr)
	}
	c := r.svc.commands()
	if len(c) != 1 || c[0].entity != swB || c[0].command != "turn_on" || c[0].params["brightness_pct"] != 40.0 {
		t.Fatalf("calls = %+v", c)
	}
	if got := r.eng.Traces()[0]; got.Name != "A to B" {
		t.Fatalf("Traces() = %+v", got)
	}
	r.svc.Apply(swA, "on", map[string]any{"linkquality": 3}) // attribute only
	r.none()
}

func TestUnavailableIsIgnoredUnlessNamed(t *testing.T) {
	r := start(t, `[{"version":1,"name":"any","triggers":[{"type":"state","entity":"`+swA+`"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"toggle"}]},
	 {"version":1,"name":"lost","triggers":[{"type":"state","entity":"`+swA+`","to":"unavailable"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"turn_off"}]}]`)
	r.svc.Apply(swA, "on", nil)
	r.none() // from unknown
	r.svc.SetAvailable(swA, false)
	if tr := r.trace(); tr.Name != "lost" {
		t.Fatalf("trace = %+v", tr)
	}
	r.none()
	r.svc.SetAvailable(swA, true)
	r.none() // from unavailable
	r.svc.Apply(swA, "off", nil)
	if tr := r.trace(); tr.Name != "any" || tr.From != "on" {
		t.Fatalf("trace = %+v", tr)
	}
}

func TestFromListAndDisabledRule(t *testing.T) {
	r := start(t, `[{"version":1,"name":"off","enabled":false,"triggers":[{"type":"state","entity":"`+swA+`"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"toggle"}]},
	 {"version":1,"name":"from","triggers":[{"type":"state","entity":"`+swA+`","from":["on","x"],"to":"off"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"toggle"}]}]`)
	r.svc.Apply(swA, "off", nil)
	r.svc.Apply(swA, "on", nil)
	r.svc.Apply(swA, "off", nil)
	if tr := r.trace(); tr.Name != "from" {
		t.Fatalf("trace = %+v", tr)
	}
	r.none()
}

func TestStopOnErrorAndContinue(t *testing.T) {
	r := start(t, `[{"version":1,"name":"stop","triggers":[{"type":"state","entity":"`+swA+`","to":"on"}],
	 "actions":[{"type":"command","entity":"`+bad+`","command":"toggle"},{"type":"command","entity":"`+swB+`","command":"toggle"}]},
	 {"version":1,"name":"go on","triggers":[{"type":"state","entity":"`+swA+`","to":"off"}],
	 "actions":[{"type":"command","entity":"`+bad+`","command":"toggle","continue_on_error":true},{"type":"command","entity":"`+swB+`","command":"toggle"}]}]`)
	r.svc.Apply(swA, "off", nil)
	r.svc.Apply(swA, "on", nil)
	tr := r.trace()
	if tr.Result != ResultStoppedOnError || len(tr.Steps) != 1 || tr.Steps[0].Result != service.CodeEntityUnavailable {
		t.Fatalf("trace = %+v", tr)
	}
	r.svc.Apply(swA, "off", nil)
	tr = r.trace()
	if tr.Result != ResultCompleted || len(tr.Steps) != 2 || tr.Steps[1].Path != "actions/1" {
		t.Fatalf("trace = %+v", tr)
	}
}

func TestLoopProtection(t *testing.T) {
	r := start(t, `[{"version":1,"name":"loop","triggers":[{"type":"state","entity":"`+swA+`"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"toggle"}]}]`)
	r.svc.Apply(swA, "off", nil)
	v := []string{"on", "off"}
	for i := range loopRuns {
		r.svc.Apply(swA, v[i%2], nil)
		if tr := r.trace(); tr.Result != ResultCompleted {
			t.Fatalf("run %d: %+v", i, tr)
		}
	}
	r.svc.Apply(swA, "on", nil)
	if tr := r.trace(); tr.Result != ResultDisabledByLoops {
		t.Fatalf("trace = %+v", tr)
	}
	r.svc.Apply(swA, "off", nil)
	r.none()

	// Runs spread over more than the window are fine.
	r2 := start(t, `[{"version":1,"name":"slow","triggers":[{"type":"state","entity":"`+swA+`"}],
	 "actions":[{"type":"command","entity":"`+swB+`","command":"toggle"}]}]`)
	r2.svc.Apply(swA, "off", nil)
	for i := range loopRuns + 5 {
		r2.clk.Advance(time.Second)
		r2.svc.Apply(swA, v[i%2], nil)
		if tr := r2.trace(); tr.Result != ResultCompleted {
			t.Fatalf("run %d: %+v", i, tr)
		}
	}
}

func TestParse(t *testing.T) {
	ok := `{"version":1,"name":"n","mode":"restart","triggers":[{"type":"state","entity":"a.b","to":1}],"actions":[{"type":"command","entity":"a.b","command":"x","params":{"l":[1,2]}}]}`
	rules, errs, err := Parse([]byte(`[` + ok + `]`))
	if err != nil || len(errs) != 0 || len(rules) != 1 || rules[0].Triggers[0].To[0] != "1" {
		t.Fatal(rules, errs, err)
	}
	if l := rules[0].Actions[0].Params["l"].([]any); l[0] != 1.0 {
		t.Fatalf("params = %v", l)
	}
	if _, _, err := Parse([]byte(`{}`)); err == nil {
		t.Fatal("an object is not an array")
	}
	for _, c := range []string{
		`{"version":2,"name":"n","triggers":[{"type":"state","entity":"a.b"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"","triggers":[{"type":"state","entity":"a.b"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","mode":"queued","triggers":[{"type":"state","entity":"a.b"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b"}],"actions":[]}`,
		`{"version":1,"name":"n","triggers":[{"type":"time","at":"07:00"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b"}],"actions":[{"type":"delay","seconds":1}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b"}],"conditions":[{"type":"state"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b","to":null}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b","to":{}}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b","to":[]}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`{"version":1,"name":"n","triggers":[{"type":"state","entity":"a.b","for":"PT1M"}],"actions":[{"type":"command","entity":"a.b","command":"x"}]}`,
		`[1]`,
	} {
		rules, errs, err := Parse([]byte(`[` + c + `]`))
		if err != nil || len(errs) != 1 || len(rules) != 0 {
			t.Errorf("%s: rules=%v errs=%v err=%v", c, rules, errs, err)
		}
	}
	// The shared fixtures use features beyond M1; they are reported, not fatal.
	raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", "examples", "valid", "automation-all-types.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, errs, err := Parse([]byte("[" + string(raw) + "]")); err != nil || len(errs) != 1 || !strings.Contains(errs[0].Error(), "automation 0") {
		t.Fatal(errs, err)
	}
}

func TestLoadFile(t *testing.T) {
	dir := t.TempDir()
	if rules, _, err := LoadFile(filepath.Join(dir, FileName)); err != nil || rules != nil {
		t.Fatal(rules, err)
	}
	p := filepath.Join(dir, FileName)
	if err := os.WriteFile(p, []byte(aToB), 0o600); err != nil {
		t.Fatal(err)
	}
	if rules, _, err := LoadFile(p); err != nil || len(rules) != 1 {
		t.Fatal(rules, err)
	}
	if _, _, err := LoadFile(dir); err == nil || errors.Is(err, os.ErrNotExist) {
		t.Fatal("reading a directory must fail", err)
	}
}

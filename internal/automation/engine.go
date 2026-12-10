// Package automation runs automations (FR-30–36, rule-format §3–§6): a
// trigger index over the state bus, time and sun jobs on the scheduler,
// conditions, actions with delays and waits that survive restarts, run
// modes, loop protection and one trace per run.
package automation

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Loop protection (rule-format §6.3) and the bus queue.
const (
	loopRuns   = 20
	loopWindow = 10 * time.Second
	queueSize  = 4096
)

// Run results (rule-format §6.4).
const (
	ResultCompleted        = "completed"
	ResultConditionsFailed = "conditions_failed"
	ResultStoppedOnError   = "stopped_on_error"
	ResultWaitTimeout      = "wait_timeout"
	ResultCancelled        = "cancelled_by_restart_mode"
	ResultDropped          = "dropped_after_restart"
	ResultSkipped          = "skipped_already_running"
	ResultDisabledByLoops  = "disabled_by_loop_protection"
	ResultDeleted          = "cancelled_by_delete"
)

// Kinds of pending timers this engine saves (arch §7.3).
const (
	timerDelay = "delay"
	timerWait  = "wait"
	timerFor   = "for"
)

var (
	errShutdown = errors.New("automation: shutting down")
	errRestart  = errors.New("automation: restarted by its mode")
	errDeleted  = errors.New("automation: deleted")
)

// Service is the part of the service layer the engine uses.
type Service interface {
	SubscribeAll(size int) *state.Sub
	States(ids []string) []state.State
	Entity(id string) (service.Entity, bool)
	Command(ctx context.Context, entityID, name string, params map[string]any) (service.Accepted, error)
	ApplyScene(ctx context.Context, id string) ([]service.SceneFailure, error)
	Notify(ctx context.Context, title, message string) (service.Notification, error)
	Automations() []service.Automation
	Automation(id string) (service.Automation, bool)
	SetAutomationEnabled(ctx context.Context, id string, enabled bool) (service.Automation, error)
	SetAutomationRunner(r service.AutomationRunner)
	RunStarted(id, runID string)
	RunFinished(ctx context.Context, id, runID string, trace json.RawMessage)
}

// TimerStore keeps pending timers across restarts (internal/store).
type TimerStore interface {
	PendingTimers(ctx context.Context) ([]store.TimerRow, error)
	PutTimer(ctx context.Context, r store.TimerRow) error
	DeleteTimer(ctx context.Context, id string) error
	DeleteTimersOf(ctx context.Context, owner string) error
}

// Options configures an Engine.
type Options struct {
	Service Service
	// Timers saves delays, waits and for timers; nil keeps them in memory.
	Timers TimerStore
	Clock  clock.Clock
	Logger *slog.Logger
	// Place returns the timezone and location (settings); nil means UTC
	// with no location, so sun triggers never fire.
	Place func() scheduler.Place
	// OnTrace, if set, is called after every run (benchmarks, tests).
	OnTrace func(Trace)
}

// Engine runs automations. It implements service.AutomationRunner.
type Engine struct {
	opts  Options
	sched *scheduler.Scheduler

	mu      sync.Mutex
	ctx     context.Context // the Run context; nil before Run
	bg      context.Context // ctx without its cancel: saves that outlive a run
	autos   map[string]*auto
	index   map[string][]ref // entity → its state, numeric and event triggers
	last    map[string]state.State
	pressed map[string]pressKey
	runs    map[string]*run // automation → its run in progress
	starts  map[string][]time.Time
	changed chan struct{} // closed and replaced on every state change (wait)
	wg      sync.WaitGroup

	ready   chan struct{}     // closed once Run has loaded and resumed
	waiting func(path string) // tests: a run is blocked in a delay or wait
}

type auto struct {
	id   string
	doc  rules.Automation
	jobs []*scheduler.Job
	fors map[int]*pendingFor
	in   map[int]numericState
}

type ref struct {
	a   *auto
	idx int
}

type numericState struct{ inside, numeric bool }

type pendingFor struct {
	timer clock.Timer
	value string
	rowID string
}

type pressKey struct {
	at        any
	eventType string
}

func keyOf(st state.State) pressKey {
	typ, _ := st.Attributes["event_type"].(string)
	return pressKey{at: st.State, eventType: typ}
}

// New returns an engine. Run starts it.
func New(opts Options) *Engine {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.Place == nil {
		opts.Place = func() scheduler.Place { return scheduler.Place{Loc: time.UTC} }
	}
	return &Engine{opts: opts, autos: map[string]*auto{}, index: map[string][]ref{}, runs: map[string]*run{},
		starts: map[string][]time.Time{}, changed: make(chan struct{}), ready: make(chan struct{})}
}

func (e *Engine) loc() *time.Location {
	if l := e.opts.Place().Loc; l != nil {
		return l
	}
	return time.UTC
}

// Run loads the automations, resumes saved runs and reacts to events until
// ctx is cancelled. Runs in progress are then stopped; their saved timers
// are kept for the next start.
func (e *Engine) Run(ctx context.Context) error {
	e.sched = scheduler.New(e.opts.Clock)
	defer e.sched.Close()
	sub := e.opts.Service.SubscribeAll(queueSize)
	all := e.opts.Service.Automations()
	e.mu.Lock()
	e.ctx, e.bg = ctx, context.WithoutCancel(ctx)
	e.seed()
	for _, a := range all {
		e.loadLocked(a) //nolint:contextcheck // runs and timers belong to the engine, not to the caller
	}
	e.mu.Unlock()
	e.opts.Service.SetAutomationRunner(e)
	e.resume(ctx)
	close(e.ready)
	for {
		e.loop(ctx, sub)
		sub.Close()
		if ctx.Err() != nil {
			break
		}
		e.opts.Logger.Warn("automation engine fell behind, resubscribing")
		sub = e.opts.Service.SubscribeAll(queueSize)
		e.mu.Lock()
		e.seed()
		e.mu.Unlock()
	}
	e.mu.Lock()
	for _, r := range e.runs {
		r.cancel(errShutdown)
	}
	for _, a := range e.autos {
		e.unloadLocked(a, false)
	}
	e.mu.Unlock()
	e.wg.Wait()
	return nil
}

// seed records the current states; the caller holds e.mu.
func (e *Engine) seed() {
	e.last, e.pressed = map[string]state.State{}, map[string]pressKey{}
	for _, st := range e.opts.Service.States(nil) {
		e.last[st.EntityID] = st
		e.pressed[st.EntityID] = keyOf(st)
	}
}

func (e *Engine) loop(ctx context.Context, sub *state.Sub) {
	for {
		select {
		case <-ctx.Done():
			return
		case ev, ok := <-sub.C():
			if !ok {
				return
			}
			e.handle(ev) //nolint:contextcheck // runs and timers belong to the engine, not to the caller
		}
	}
}

func (e *Engine) handle(ev state.Event) {
	switch ev.Type {
	case state.EventStateChanged:
		e.onState(ev.Data.(state.State))
	case service.EventHelper:
		data, _ := ev.Data.(map[string]any)
		typ, _ := data["event_type"].(string)
		e.onEvent(ev.EntityID, typ, e.opts.Clock.Now())
	case service.EventAutomationChanged:
		data, _ := ev.Data.(map[string]any)
		id, _ := data["automation_id"].(string)
		e.reload(id)
	}
}

// reload applies a saved, changed or deleted automation.
func (e *Engine) reload(id string) {
	a, ok := e.opts.Service.Automation(id)
	e.mu.Lock()
	defer e.mu.Unlock()
	if old := e.autos[id]; old != nil {
		e.unloadLocked(old, !ok)
	}
	if !ok {
		if r := e.runs[id]; r != nil {
			r.cancel(errDeleted)
		}
		if e.opts.Timers != nil {
			_ = e.opts.Timers.DeleteTimersOf(e.bg, id)
		}
		return
	}
	e.loadLocked(a)
}

// loadLocked indexes an automation's triggers and arms its jobs.
func (e *Engine) loadLocked(sa service.Automation) {
	a := &auto{id: sa.ID, doc: sa.Doc, fors: map[int]*pendingFor{}, in: map[int]numericState{}}
	e.autos[a.id] = a
	delete(e.starts, a.id) // saving it again (e.g. turning it back on) starts a new window
	if !a.doc.Enabled {
		return
	}
	for i, t := range a.doc.Triggers {
		switch t.Type {
		case "state", "event":
			e.index[t.Entity] = append(e.index[t.Entity], ref{a, i})
		case "numeric":
			e.index[t.Entity] = append(e.index[t.Entity], ref{a, i})
			v, num := e.numeric(e.last[t.Entity], t.Attribute)
			a.in[i] = numericState{inside: num && inRange(v, t.Above, t.Below), numeric: num}
		case "time":
			a.jobs = append(a.jobs, e.sched.Every(scheduler.Daily(t.At, t.Weekdays, e.loc), e.timeFired(a, i)))
		case "sun":
			a.jobs = append(a.jobs, e.sched.Every(scheduler.Sun(t.Event, t.Offset, e.opts.Place), e.timeFired(a, i)))
		}
	}
}

// unloadLocked removes an automation's triggers. dropTimers also deletes
// its saved for timers.
func (e *Engine) unloadLocked(a *auto, dropTimers bool) {
	delete(e.autos, a.id)
	for ent, refs := range e.index {
		refs = slices.DeleteFunc(refs, func(r ref) bool { return r.a == a })
		if len(refs) == 0 {
			delete(e.index, ent)
		} else {
			e.index[ent] = refs
		}
	}
	for _, j := range a.jobs {
		j.Stop()
	}
	for i := range a.fors {
		e.cancelForLocked(a, i, dropTimers)
	}
}

// Reschedule re-arms time and sun triggers after the timezone or location
// changed (rule-format §3.4).
func (e *Engine) Reschedule() {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, a := range e.autos {
		for _, j := range a.jobs {
			j.Reset()
		}
	}
}

func (e *Engine) timeFired(a *auto, idx int) func(time.Time) {
	return func(at time.Time) {
		t := a.doc.Triggers[idx]
		tr := map[string]any{"index": idx, "type": t.Type, "at": at}
		if t.Type == "sun" {
			tr["event"] = t.Event
		}
		e.mu.Lock()
		if e.autos[a.id] != a {
			e.mu.Unlock()
			return // replaced meanwhile
		}
		e.startLocked(a, firing{trigger: tr, at: at, changedAt: at}, true)
		e.mu.Unlock()
	}
}

// valueOf is the value a trigger or condition compares: the state, or an
// attribute, formatted as a string (§3.1).
func valueOf(st state.State, attr string) string {
	if attr == "" || !st.Available {
		return format(st.State)
	}
	v, ok := st.Attributes[attr]
	if !ok {
		return state.Unknown
	}
	return format(v)
}

func format(v any) string {
	switch x := v.(type) {
	case nil:
		return state.Unknown
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case int:
		return strconv.Itoa(x)
	case bool:
		return strconv.FormatBool(x)
	}
	b, _ := json.Marshal(v) // attribute values are JSON values
	return string(b)
}

func (e *Engine) numeric(st state.State, attr string) (float64, bool) {
	if !st.Available {
		return 0, false
	}
	v := st.State
	if attr != "" {
		v = st.Attributes[attr]
	}
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case string:
		f, err := strconv.ParseFloat(x, 64)
		return f, err == nil
	}
	return 0, false
}

func inRange(v float64, above, below *float64) bool {
	return (above == nil || v > *above) && (below == nil || v < *below)
}

func (e *Engine) onState(st state.State) {
	e.mu.Lock()
	defer e.mu.Unlock()
	old, seen := e.last[st.EntityID]
	e.last[st.EntityID] = st
	close(e.changed)
	e.changed = make(chan struct{})
	domain := st.EntityID[:max(0, indexByte(st.EntityID, '.'))]
	if domain == "event" {
		key := keyOf(st)
		prev := e.pressed[st.EntityID]
		e.pressed[st.EntityID] = key
		if seen && old.Available && st.Available && key != prev && st.State != state.Unknown {
			e.onEventLocked(st.EntityID, key.eventType, st.LastUpdated)
		}
		return
	}
	if !seen {
		old = state.State{EntityID: st.EntityID, State: state.Unknown}
	}
	for _, r := range slices.Clone(e.index[st.EntityID]) {
		t := r.a.doc.Triggers[r.idx]
		switch t.Type {
		case "state":
			e.stateTrigger(r, t, old, st)
		case "numeric":
			e.numericTrigger(r, t, st)
		}
	}
}

func indexByte(s string, c byte) int {
	for i := range len(s) {
		if s[i] == c {
			return i
		}
	}
	return -1
}

// stateTrigger applies §3.1 to one change.
func (e *Engine) stateTrigger(r ref, t rules.Trigger, old, st state.State) {
	from, to := valueOf(old, t.Attribute), valueOf(st, t.Attribute)
	if from == to {
		return
	}
	if p := r.a.fors[r.idx]; p != nil {
		e.cancelForLocked(r.a, r.idx, true) // the value changed during for
	}
	for _, s := range []string{state.Unavailable, state.Unknown} {
		if (from == s && !t.From.Names(s)) || (to == s && !t.To.Names(s)) {
			return
		}
	}
	if !t.From.Match(from) || !t.To.Match(to) {
		return
	}
	f := firing{trigger: map[string]any{"index": r.idx, "type": "state", "entity": st.EntityID, "from": from, "to": to},
		entity: st.EntityID, state: to, changedAt: st.LastUpdated}
	if t.Attribute != "" {
		f.trigger["attribute"] = t.Attribute
	}
	e.fireAfterLocked(r, t.For, to, f)
}

// numericTrigger applies §3.5 to one change.
func (e *Engine) numericTrigger(r ref, t rules.Trigger, st state.State) {
	v, num := e.numeric(st, t.Attribute)
	inside := num && inRange(v, t.Above, t.Below)
	prev := r.a.in[r.idx]
	r.a.in[r.idx] = numericState{inside: inside, numeric: num}
	if !inside {
		if r.a.fors[r.idx] != nil {
			e.cancelForLocked(r.a, r.idx, true)
		}
		return
	}
	if prev.inside || !prev.numeric {
		return // still inside, or back from a non-numeric value
	}
	val := format(v)
	f := firing{trigger: map[string]any{"index": r.idx, "type": "numeric", "entity": st.EntityID, "to": val},
		entity: st.EntityID, state: val, changedAt: st.LastUpdated}
	e.fireAfterLocked(r, t.For, "", f)
}

// fireAfterLocked starts a run now, or after for if the value holds.
func (e *Engine) fireAfterLocked(r ref, d time.Duration, value string, f firing) {
	if d <= 0 {
		f.at = e.opts.Clock.Now()
		e.startLocked(r.a, f, true)
		return
	}
	deadline := e.opts.Clock.Now().Add(d)
	p := &pendingFor{value: value, rowID: "for_" + r.a.id + "_" + strconv.Itoa(r.idx)}
	r.a.fors[r.idx] = p
	e.armForLocked(r, p, d, deadline, f)
	if e.opts.Timers != nil {
		payload, _ := json.Marshal(forPayload{Index: r.idx, Value: value, Trigger: f.trigger, Entity: f.entity, State: f.state})
		_ = e.opts.Timers.PutTimer(e.bg, store.TimerRow{ID: p.rowID, Kind: timerFor, Owner: r.a.id,
			FireAt: deadline, Payload: payload})
	}
}

func (e *Engine) armForLocked(r ref, p *pendingFor, wait time.Duration, deadline time.Time, f firing) {
	p.timer = e.opts.Clock.AfterFunc(wait, func() {
		e.mu.Lock()
		defer e.mu.Unlock()
		if r.a.fors[r.idx] != p || e.autos[r.a.id] != r.a {
			return
		}
		delete(r.a.fors, r.idx)
		e.deleteTimer(p.rowID)
		f.at = deadline // the end of the for period (§3.1)
		e.startLocked(r.a, f, true)
	})
}

func (e *Engine) cancelForLocked(a *auto, idx int, dropRow bool) {
	p := a.fors[idx]
	if p == nil {
		return
	}
	if p.timer != nil {
		p.timer.Stop()
	}
	delete(a.fors, idx)
	if dropRow {
		e.deleteTimer(p.rowID)
	}
}

func (e *Engine) deleteTimer(id string) {
	if e.opts.Timers != nil && e.bg != nil {
		_ = e.opts.Timers.DeleteTimer(e.bg, id)
	}
}

type forPayload struct {
	Index   int            `json:"index"`
	Value   string         `json:"value,omitempty"`
	Trigger map[string]any `json:"trigger"`
	Entity  string         `json:"entity"`
	State   string         `json:"state"`
}

// onEvent handles a button press or a timer's finished or cancelled.
func (e *Engine) onEvent(entity, eventType string, at time.Time) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onEventLocked(entity, eventType, at)
}

func (e *Engine) onEventLocked(entity, eventType string, at time.Time) {
	for _, r := range slices.Clone(e.index[entity]) {
		t := r.a.doc.Triggers[r.idx]
		if t.Type != "event" || !t.EventType.Match(eventType) {
			continue
		}
		e.startLocked(r.a, firing{trigger: map[string]any{"index": r.idx, "type": "event", "entity": entity, "event_type": eventType},
			entity: entity, state: eventType, at: e.opts.Clock.Now(), changedAt: at}, true)
	}
}

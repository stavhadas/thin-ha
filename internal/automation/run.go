package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// firing is what started a run.
type firing struct {
	trigger   map[string]any
	entity    string // "" for time, sun and manual
	state     string // the new state or event type
	at        time.Time
	changedAt time.Time // when the triggering state reached the state store
}

// Trace is the record of a run (rule-format §6.4).
type Trace struct {
	AutomationID string
	RunID        string
	Name         string
	StartedAt    time.Time
	FinishedAt   time.Time
	Result       string
	Trigger      map[string]any
	Conditions   []ConditionResult
	Steps        []Step
	Notes        []string
	// ChangedAt is when the triggering state change reached the state
	// store (G-06 benchmark); zero for time, sun and manual runs.
	ChangedAt time.Time
}

// ConditionResult is one top-level condition's result.
type ConditionResult struct {
	Path   string
	Result bool
	Reason string
}

// Step is one action's result.
type Step struct {
	Path       string
	Type       string
	StartedAt  time.Time
	FinishedAt time.Time
	Result     string // ok, an error code, then/else/none for if, timeout for wait
	Err        error
}

func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

// MarshalJSON writes the trace as the API returns it. A step's error is
// {code, detail}; the API turns it into a Problem.
func (t Trace) MarshalJSON() ([]byte, error) {
	conds := []map[string]any{}
	for _, c := range t.Conditions {
		m := map[string]any{"path": c.Path, "result": c.Result}
		if c.Reason != "" {
			m["reason"] = c.Reason
		}
		conds = append(conds, m)
	}
	steps := []map[string]any{}
	for _, s := range t.Steps {
		m := map[string]any{"path": s.Path, "type": s.Type, "started_at": ts(s.StartedAt), "finished_at": ts(s.FinishedAt), "result": s.Result}
		if s.Err != nil {
			m["error"] = errorJSON(s.Err)
		}
		steps = append(steps, m)
	}
	trigger := map[string]any{}
	for k, v := range t.Trigger {
		if at, ok := v.(time.Time); ok {
			v = ts(at)
		}
		trigger[k] = v
	}
	var finished any
	if !t.FinishedAt.IsZero() {
		finished = ts(t.FinishedAt)
	}
	notes := t.Notes
	if notes == nil {
		notes = []string{}
	}
	return json.Marshal(map[string]any{"automation_id": t.AutomationID, "run_id": t.RunID, "started_at": ts(t.StartedAt),
		"finished_at": finished, "result": t.Result, "trigger": trigger, "conditions": conds, "steps": steps, "notes": notes})
}

func errorJSON(err error) map[string]any {
	m := map[string]any{"code": service.CodeOf(err)}
	var se *service.Error
	if errors.As(err, &se) && se.Code != service.CodeInternal {
		m["detail"] = se.Detail
	}
	return m
}

// resumePoint is where a run saved before a restart continues.
type resumePoint struct {
	path     string
	deadline time.Time
}

type run struct {
	e      *Engine
	a      *auto
	f      firing
	ctx    context.Context
	cancel context.CancelCauseFunc
	tr     Trace
	resume *resumePoint
}

// runPayload is what a saved delay or wait keeps (pending_timers).
type runPayload struct {
	RunID     string         `json:"run_id"`
	Path      string         `json:"path"`
	StartedAt time.Time      `json:"started_at"`
	Trigger   map[string]any `json:"trigger"`
	Entity    string         `json:"entity,omitempty"`
	State     string         `json:"state,omitempty"`
	At        time.Time      `json:"at"`
}

// Start starts a manual run (rule-format §6.6). It implements
// service.AutomationRunner.
func (e *Engine) Start(id string, checkConditions bool) (string, error) {
	sa, saved := e.opts.Service.Automation(id) // before e.mu: it asks Running
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.autos[id] == nil && saved && e.ctx != nil {
		e.loadLocked(sa) // saved just now; its automation_changed event is on its way
	}
	a := e.autos[id]
	if a == nil || e.ctx == nil {
		return "", &service.Error{Code: service.CodeNotFound, Detail: "no such automation"}
	}
	if e.runs[id] != nil && a.doc.Mode == rules.ModeSingle {
		return "", &service.Error{Code: service.CodeAlreadyRunning, Detail: "the automation is running"}
	}
	now := e.opts.Clock.Now()
	return e.startLocked(a, firing{trigger: map[string]any{"type": "manual"}, at: now}, checkConditions), nil
}

// Has reports whether the engine has loaded an automation (saving one
// reaches the engine as an event, a moment later).
func (e *Engine) Has(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.autos[id] != nil
}

// Running reports whether an automation has a run in progress.
func (e *Engine) Running(id string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.runs[id] != nil
}

// startLocked starts a run: conditions, loop protection, then the run mode
// (§6.1). It returns the run ID. The caller holds e.mu.
func (e *Engine) startLocked(a *auto, f firing, checkConditions bool) string {
	if e.ctx.Err() != nil {
		return "" // shutting down
	}
	now := e.opts.Clock.Now()
	if f.trigger["type"] != "manual" {
		f.trigger = maps.Clone(f.trigger)
		f.trigger["at"] = f.at
	}
	tr := Trace{AutomationID: a.id, RunID: ids.New("", now), Name: a.doc.Name, StartedAt: now, Trigger: f.trigger, ChangedAt: f.changedAt}
	if checkConditions {
		ok := true
		for i, c := range a.doc.Conditions {
			res, reason := e.condLocked(c, now)
			tr.Conditions = append(tr.Conditions, ConditionResult{Path: fmt.Sprintf("conditions/%d", i), Result: res, Reason: reason})
			if !res {
				ok = false
				break
			}
		}
		if !ok {
			tr.Result, tr.FinishedAt = ResultConditionsFailed, now
			e.finishAsync(tr)
			return tr.RunID
		}
	}
	if f.trigger["type"] != "manual" && e.loopyLocked(a.id, now) {
		tr.Result, tr.FinishedAt = ResultDisabledByLoops, now
		e.finishAsync(tr)
		e.disableAsync(a)
		return tr.RunID
	}
	if cur := e.runs[a.id]; cur != nil {
		if a.doc.Mode == rules.ModeSingle {
			tr.Result, tr.FinishedAt = ResultSkipped, now
			e.finishAsync(tr)
			return tr.RunID
		}
		cur.cancel(errRestart)
	}
	e.launchLocked(a, f, tr, nil)
	return tr.RunID
}

func (e *Engine) launchLocked(a *auto, f firing, tr Trace, resume *resumePoint) {
	ctx, cancel := context.WithCancelCause(e.ctx)
	r := &run{e: e, a: a, f: f, ctx: ctx, cancel: cancel, tr: tr, resume: resume}
	e.runs[a.id] = r
	e.wg.Add(1)
	go r.execute()
}

// loopyLocked records a start and reports whether the automation just
// crossed the limit (§6.3).
func (e *Engine) loopyLocked(id string, now time.Time) bool {
	keep := e.starts[id][:0]
	for _, t := range e.starts[id] {
		if now.Sub(t) < loopWindow {
			keep = append(keep, t)
		}
	}
	e.starts[id] = append(keep, now)
	return len(e.starts[id]) > loopRuns
}

// disableAsync turns an automation off and tells the user (§6.3). It runs
// outside e.mu: the service asks the engine whether it is running.
func (e *Engine) disableAsync(a *auto) {
	ctx := service.WithSource(service.WithSystem(e.bg), service.Source{Kind: "automation", ID: a.id})
	e.opts.Logger.Warn("automation disabled by loop protection", "automation", a.doc.Name)
	e.wg.Go(func() {
		if _, err := e.opts.Service.SetAutomationEnabled(ctx, a.id, false); err != nil {
			e.opts.Logger.Error("automation not disabled", "automation", a.doc.Name, "err", err)
		}
		msg := fmt.Sprintf("“%s” started more than %d runs in %d seconds, so it was turned off. Check it for a loop, then turn it on again.",
			a.doc.Name, loopRuns, int(loopWindow/time.Second))
		if _, err := e.opts.Service.Notify(ctx, "Automation turned off", msg); err != nil {
			e.opts.Logger.Warn("loop notification not sent", "err", err)
		}
	})
}

func (e *Engine) finishAsync(tr Trace) {
	e.wg.Go(func() { e.record(e.bg, tr) })
}

func (e *Engine) record(ctx context.Context, tr Trace) {
	raw, _ := json.Marshal(tr) // a Trace always marshals
	e.opts.Service.RunFinished(ctx, tr.AutomationID, tr.RunID, raw)
	if e.opts.OnTrace != nil {
		e.opts.OnTrace(tr)
	}
}

func (r *run) execute() {
	defer r.e.wg.Done()
	r.e.opts.Service.RunStarted(r.a.id, r.tr.RunID)
	res := r.actions("actions", r.a.doc.Actions)
	if res == "" {
		res = ResultCompleted
	}
	r.e.mu.Lock()
	if r.e.runs[r.a.id] == r {
		delete(r.e.runs, r.a.id)
	}
	r.e.mu.Unlock()
	r.cancel(nil)
	if res == errShutdown.Error() {
		return // saved timers are kept; the run resumes after the restart
	}
	r.tr.Result, r.tr.FinishedAt = res, r.e.opts.Clock.Now()
	r.e.opts.Logger.Info("automation ran", "automation", r.a.doc.Name, "result", res)
	r.e.record(context.WithoutCancel(r.ctx), r.tr)
}

// stopped returns the run's result once it was cancelled, or "".
func (r *run) stopped() string {
	cause := context.Cause(r.ctx)
	switch {
	case cause == nil:
		return ""
	case errors.Is(cause, errRestart):
		return ResultCancelled
	case errors.Is(cause, errDeleted):
		return ResultDeleted
	}
	return errShutdown.Error()
}

// actions runs a list; it returns "" to go on or the run's result.
func (r *run) actions(prefix string, list []rules.Action) string {
	for i, a := range list {
		p := fmt.Sprintf("%s/%d", prefix, i)
		if r.resume != nil {
			switch {
			case r.resume.path == p:
				// the saved delay or wait: handled below with its deadline
			case strings.HasPrefix(r.resume.path, p+"/") && a.Type == "if":
				branch, list := "then", a.Then
				if strings.HasPrefix(r.resume.path, p+"/else/") {
					branch, list = "else", a.Else
				}
				r.step(Step{Path: p, Type: "if", Result: branch})
				if res := r.actions(p+"/"+branch, list); res != "" {
					return res
				}
				continue
			default:
				continue // ran before the restart
			}
		}
		if res := r.action(p, a); res != "" {
			return res
		}
	}
	return ""
}

func (r *run) step(s Step) {
	now := r.e.opts.Clock.Now()
	if s.StartedAt.IsZero() {
		s.StartedAt = now
	}
	s.FinishedAt = now
	r.tr.Steps = append(r.tr.Steps, s)
}

func (r *run) action(p string, a rules.Action) string {
	if res := r.stopped(); res != "" {
		return res
	}
	start := r.e.opts.Clock.Now()
	var err error
	switch a.Type {
	case "command":
		ctx := service.WithSource(r.ctx, service.Source{Kind: "automation", ID: r.a.doc.Name})
		_, err = r.e.opts.Service.Command(ctx, a.Entity, a.Command, a.Params)
	case "scene":
		ctx := service.WithSource(r.ctx, service.Source{Kind: "automation", ID: r.a.doc.Name})
		var failed []service.SceneFailure
		if failed, err = r.e.opts.Service.ApplyScene(ctx, a.Scene); err == nil && len(failed) > 0 {
			err = failed[0].Err
		}
	case "notify":
		ctx := service.WithSource(r.ctx, service.Source{Kind: "automation", ID: r.a.id})
		_, err = r.e.opts.Service.Notify(ctx, r.fill(a.Title), r.fill(a.Message))
	case "delay":
		deadline := start.Add(a.Duration)
		if r.resume != nil {
			deadline, r.resume = r.resume.deadline, nil
		}
		if res := r.sleep(p, timerDelay, deadline, nil); res != "" {
			return res
		}
		r.step(Step{Path: p, Type: a.Type, StartedAt: start, Result: "ok"})
		return ""
	case "wait":
		deadline := start.Add(a.Timeout)
		if r.resume != nil {
			deadline, r.resume = r.resume.deadline, nil
		}
		res := r.sleep(p, timerWait, deadline, a.Until)
		switch res {
		case "":
			r.step(Step{Path: p, Type: a.Type, StartedAt: start, Result: "ok"})
			return ""
		case ResultWaitTimeout:
			r.step(Step{Path: p, Type: a.Type, StartedAt: start, Result: "timeout"})
			if a.OnTimeout == "continue" {
				return ""
			}
		}
		return res
	case "if":
		ok := r.e.conds(a.Conditions)
		branch, list := "then", a.Then
		if !ok {
			branch, list = "else", a.Else
			if len(list) == 0 {
				branch = "none"
			}
		}
		r.step(Step{Path: p, Type: a.Type, StartedAt: start, Result: branch})
		if branch == "none" {
			return ""
		}
		return r.actions(p+"/"+branch, list)
	}
	if res := r.stopped(); res != "" && err != nil {
		return res
	}
	s := Step{Path: p, Type: a.Type, StartedAt: start, Result: "ok"}
	if err != nil {
		s.Result, s.Err = service.CodeOf(err), err
	}
	r.step(s)
	if err != nil && !a.ContinueOnError {
		return ResultStoppedOnError
	}
	return ""
}

// sleep waits until deadline, or for until to become true (a wait). The
// wait is saved so it survives a restart (§6.2). It returns "" when done,
// ResultWaitTimeout when a wait timed out, or the result of a cancelled
// run.
func (r *run) sleep(p, kind string, deadline time.Time, until *rules.Condition) string {
	if until != nil && r.e.conds([]rules.Condition{*until}) {
		return ""
	}
	rowID := "run_" + r.tr.RunID
	if t := r.e.opts.Timers; t != nil {
		payload, _ := json.Marshal(runPayload{RunID: r.tr.RunID, Path: p, StartedAt: r.tr.StartedAt, Trigger: r.f.trigger,
			Entity: r.f.entity, State: r.f.state, At: r.f.at})
		if err := t.PutTimer(context.WithoutCancel(r.ctx), store.TimerRow{ID: rowID, Kind: kind, Owner: r.a.id, FireAt: deadline, Payload: payload}); err != nil {
			r.e.opts.Logger.Warn("timer not saved", "automation", r.a.doc.Name, "err", err)
		}
	}
	res := r.wait(deadline, until)
	if res != errShutdown.Error() {
		r.e.deleteTimer(rowID)
	}
	return res
}

func (r *run) wait(deadline time.Time, until *rules.Condition) string {
	var timeout <-chan time.Time
	if d := deadline.Sub(r.e.opts.Clock.Now()); d > 0 {
		timeout = r.e.opts.Clock.After(d)
	} else { // already due (resumed late, §6.2)
		due := make(chan time.Time, 1)
		due <- deadline
		timeout = due
	}
	if r.e.waiting != nil {
		r.e.waiting(r.tr.RunID)
	}
	for {
		var changed <-chan struct{}
		var held chan struct{}
		stop := func() bool { return false }
		if until != nil {
			r.e.mu.Lock()
			changed = r.e.changed
			now := r.e.opts.Clock.Now()
			ok, _ := r.e.condLocked(*until, now)
			left := r.e.holdLocked(*until, now)
			r.e.mu.Unlock()
			if ok {
				return ""
			}
			if left > 0 {
				// No state changes when a "for" is up, so check again then.
				held = make(chan struct{})
				stop = r.e.opts.Clock.AfterFunc(left, func() { close(held) }).Stop
			}
		}
		select {
		case <-r.ctx.Done():
			stop()
			return r.stopped()
		case <-timeout:
			stop()
			if until != nil {
				return ResultWaitTimeout
			}
			return ""
		case <-changed:
			stop()
		case <-held:
		}
	}
}

// holdLocked is the time left until the next "for" in c is up, or 0 when
// none is running. The caller holds e.mu.
func (e *Engine) holdLocked(c rules.Condition, now time.Time) time.Duration {
	var next time.Duration
	if st, ok := e.last[c.Entity]; ok && c.Type == "state" && c.For > 0 && c.Is.Match(valueOf(st, c.Attribute)) {
		next = max(0, c.For-now.Sub(st.LastChanged))
	}
	for _, sub := range c.Conditions {
		if d := e.holdLocked(sub, now); d > 0 && (next == 0 || d < next) {
			next = d
		}
	}
	return next
}

// fill replaces the notify placeholders (§5).
func (r *run) fill(s string) string {
	if !strings.Contains(s, "{") {
		return s
	}
	name := ""
	if r.f.entity != "" {
		if e, ok := r.e.opts.Service.Entity(r.f.entity); ok {
			name = e.Name
		}
	}
	at := r.f.at
	if at.IsZero() {
		at = r.tr.StartedAt
	}
	at = at.In(r.e.loc())
	return strings.NewReplacer("{trigger.entity_name}", name, "{trigger.state}", r.f.state,
		"{automation.name}", r.a.doc.Name, "{time}", at.Format("15:04"), "{date}", at.Format("2006-01-02")).Replace(s)
}

// conds evaluates conditions now (all must hold).
func (e *Engine) conds(list []rules.Condition) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opts.Clock.Now()
	for _, c := range list {
		if ok, _ := e.condLocked(c, now); !ok {
			return false
		}
	}
	return true
}

// condLocked evaluates one condition (§4) and says why it is false.
func (e *Engine) condLocked(c rules.Condition, now time.Time) (bool, string) {
	switch c.Type {
	case "and", "or", "not":
		n := 0
		for _, sub := range c.Conditions {
			if ok, _ := e.condLocked(sub, now); ok {
				n++
			}
		}
		switch {
		case c.Type == "and" && n < len(c.Conditions):
			return false, "not all are true"
		case c.Type == "or" && n == 0:
			return false, "none is true"
		case c.Type == "not" && n > 0:
			return false, "one is true"
		}
		return true, ""
	case "state":
		st, ok := e.last[c.Entity]
		if !ok {
			return false, c.Entity + " does not exist"
		}
		v := valueOf(st, c.Attribute)
		if (v == state.Unavailable || v == state.Unknown) && !c.Is.Names(v) {
			return false, "it is " + v
		}
		if !c.Is.Match(v) {
			return false, "it is " + v
		}
		if c.For > 0 && now.Sub(st.LastChanged) < c.For {
			return false, "not for long enough"
		}
		return true, ""
	case "numeric":
		st, ok := e.last[c.Entity]
		if !ok {
			return false, c.Entity + " does not exist"
		}
		v, num := e.numeric(st, c.Attribute)
		if !num {
			return false, "it is " + valueOf(st, c.Attribute)
		}
		if !inRange(v, c.Above, c.Below) {
			return false, "it is " + format(v)
		}
		return true, ""
	case "time":
		return timeCond(c, now.In(e.loc()))
	case "sun":
		return e.sunCond(c, now)
	}
	return false, "unknown condition"
}

func timeCond(c rules.Condition, now time.Time) (bool, string) {
	m := now.Hour()*60 + now.Minute()
	after, before := 0, 24*60
	if c.After != nil {
		after = c.After.Hour*60 + c.After.Minute
	}
	if c.Before != nil {
		before = c.Before.Hour*60 + c.Before.Minute
	}
	day := now.Weekday()
	var in bool
	if after <= before {
		in = m >= after && m < before
	} else { // crosses midnight; the window starts the day before after midnight
		in = m >= after || m < before
		if m < before {
			day = (day + 6) % 7
		}
	}
	if !in {
		return false, "outside the time window"
	}
	if len(c.Weekdays) > 0 && !containsDay(c.Weekdays, day) {
		return false, "not on " + strings.ToLower(day.String()[:3])
	}
	return true, ""
}

func containsDay(days []time.Weekday, d time.Weekday) bool {
	for _, x := range days {
		if x == d {
			return true
		}
	}
	return false
}

// sunCond applies the sun condition: after one event and/or before the
// other; a window from a later to an earlier event crosses midnight.
func (e *Engine) sunCond(c rules.Condition, now time.Time) (bool, string) {
	p := e.opts.Place()
	if !p.Has {
		return false, "the location is not set"
	}
	loc := p.Loc
	if loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	rise, set, ok := scheduler.SunTimes(local, p.Lat, p.Lon, loc)
	if !ok {
		return false, "no sunrise or sunset today"
	}
	at := func(event string, off time.Duration) time.Time {
		if event == scheduler.Sunrise {
			return rise.Add(off)
		}
		return set.Add(off)
	}
	var in bool
	switch {
	case c.SunAfter != "" && c.SunBefore != "":
		a, b := at(c.SunAfter, c.AfterOff), at(c.SunBefore, c.BeforeOff)
		if a.Before(b) {
			in = !now.Before(a) && now.Before(b)
		} else {
			in = !now.Before(a) || now.Before(b)
		}
	case c.SunAfter != "":
		in = !now.Before(at(c.SunAfter, c.AfterOff))
	default:
		in = now.Before(at(c.SunBefore, c.BeforeOff))
	}
	if !in {
		return false, "outside the sun window"
	}
	return true, ""
}

// resume continues what was saved before a restart (§6.2): delays and
// waits resume their run, for timers re-arm if the value still holds.
// Deadlines passed by more than 5 minutes are dropped.
func (e *Engine) resume(ctx context.Context) {
	if e.opts.Timers == nil {
		return
	}
	rows, err := e.opts.Timers.PendingTimers(ctx)
	if err != nil {
		e.opts.Logger.Error("pending timers not read", "err", err)
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.opts.Clock.Now()
	for _, row := range rows {
		a := e.autos[row.Owner]
		switch row.Kind {
		case timerDelay, timerWait:
		case timerFor:
			e.resumeForLocked(a, row, now) //nolint:contextcheck // runs and timers belong to the engine, not to the caller
			continue
		default:
			continue // not an automation's
		}
		var p runPayload
		if a == nil || json.Unmarshal(row.Payload, &p) != nil {
			e.deleteTimer(row.ID)
			continue
		}
		f := firing{trigger: p.Trigger, entity: p.Entity, state: p.State, at: p.At}
		tr := Trace{AutomationID: a.id, RunID: p.RunID, Name: a.doc.Name, StartedAt: p.StartedAt, Trigger: p.Trigger,
			Notes: []string{"resumed_after_restart"}}
		wait, drop := scheduler.Restore(now, row.FireAt)
		if drop {
			e.deleteTimer(row.ID)
			tr.Result, tr.FinishedAt, tr.Notes = ResultDropped, now, nil
			e.finishAsync(tr)
			continue
		}
		e.launchLocked(a, f, tr, &resumePoint{path: p.Path, deadline: now.Add(wait)}) //nolint:contextcheck // runs and timers belong to the engine, not to the caller
	}
}

func (e *Engine) resumeForLocked(a *auto, row store.TimerRow, now time.Time) {
	var p forPayload
	if a == nil || json.Unmarshal(row.Payload, &p) != nil || p.Index >= len(a.doc.Triggers) || !a.doc.Enabled {
		e.deleteTimer(row.ID)
		return
	}
	t := a.doc.Triggers[p.Index]
	st := e.last[t.Entity]
	holds := false
	switch t.Type {
	case "state":
		holds = valueOf(st, t.Attribute) == p.Value
	case "numeric":
		v, num := e.numeric(st, t.Attribute)
		holds = num && inRange(v, t.Above, t.Below)
	}
	wait, drop := scheduler.Restore(now, row.FireAt)
	if !holds || drop {
		e.deleteTimer(row.ID)
		return
	}
	pf := &pendingFor{value: p.Value, rowID: row.ID}
	a.fors[p.Index] = pf
	e.armForLocked(ref{a, p.Index}, pf, wait, now.Add(wait),
		firing{trigger: p.Trigger, entity: p.Entity, state: p.State, changedAt: st.LastUpdated})
}

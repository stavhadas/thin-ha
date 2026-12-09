// Package automation runs automations (FR-30–35). M1 has the minimal path
// that proves the wiring: state triggers and command actions, read from a
// rule file (roadmap M1, decision 0006). Each run records a trace with the
// timestamps the G-06 benchmark uses.
package automation

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

// Loop protection (rule-format §6.3).
const (
	loopRuns   = 20
	loopWindow = 10 * time.Second
	queueSize  = 4096
)

// Run results (rule-format §6.4).
const (
	ResultCompleted       = "completed"
	ResultStoppedOnError  = "stopped_on_error"
	ResultDisabledByLoops = "disabled_by_loop_protection"
)

// Step is one action's result.
type Step struct {
	Path       string
	StartedAt  time.Time
	FinishedAt time.Time
	Result     string // ok or an error code
}

// Trace is the record of a run (rule-format §6.4).
type Trace struct {
	Rule       int
	Name       string
	Entity     string    // the trigger's entity
	From, To   string    // the state change
	ChangedAt  time.Time // when the state changed (the report reached state)
	StartedAt  time.Time
	FinishedAt time.Time
	Result     string
	Steps      []Step
}

// Service is the part of the service layer the engine uses.
type Service interface {
	SubscribeAll(size int) *state.Sub
	States(ids []string) []state.State
	Command(ctx context.Context, entityID, name string, params map[string]any) (service.Accepted, error)
}

// Options configures an Engine.
type Options struct {
	Service Service
	Clock   clock.Clock
	Logger  *slog.Logger
	Rules   []Rule
	// OnTrace, if set, is called after every run (benchmarks, tests).
	OnTrace func(Trace)
}

// Engine runs the rules.
type Engine struct {
	opts Options

	mu       sync.Mutex
	last     map[string]string // entity → last state
	runs     map[int][]time.Time
	disabled map[int]bool
	traces   map[int]Trace
}

// New returns an engine. Run starts it.
func New(opts Options) *Engine {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	return &Engine{opts: opts, last: map[string]string{}, runs: map[int][]time.Time{},
		disabled: map[int]bool{}, traces: map[int]Trace{}}
}

// Traces returns the last trace of each rule that has run.
func (e *Engine) Traces() map[int]Trace {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make(map[int]Trace, len(e.traces))
	for k, v := range e.traces {
		out[k] = v
	}
	return out
}

// Run reacts to state changes until ctx is cancelled.
func (e *Engine) Run(ctx context.Context) error {
	for ctx.Err() == nil {
		sub := e.opts.Service.SubscribeAll(queueSize)
		e.mu.Lock()
		for _, st := range e.opts.Service.States(nil) {
			e.last[st.EntityID] = format(st.State)
		}
		e.mu.Unlock()
		e.loop(ctx, sub)
		sub.Close()
		if sub.Overflowed() {
			e.opts.Logger.Warn("automation engine fell behind, resubscribing")
		}
	}
	return nil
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
			if ev.Type == state.EventStateChanged {
				e.onState(ctx, ev.Data.(state.State))
			}
		}
	}
}

func (e *Engine) onState(ctx context.Context, st state.State) {
	now := format(st.State)
	e.mu.Lock()
	old, seen := e.last[st.EntityID]
	e.last[st.EntityID] = now
	e.mu.Unlock()
	if seen && old == now {
		return // an attribute changed, not the state
	}
	for i, r := range e.opts.Rules {
		if !r.enabled() || e.isDisabled(i) {
			continue
		}
		for _, t := range r.Triggers {
			if t.Entity == st.EntityID && fires(t, old, now) {
				e.run(ctx, i, r, Trace{Entity: st.EntityID, From: old, To: now, ChangedAt: st.LastUpdated})
				break
			}
		}
	}
}

// fires applies §3.1: changes to or from unavailable/unknown are ignored
// unless from or to names them.
func fires(t Trigger, from, to string) bool {
	for _, s := range []string{state.Unavailable, state.Unknown} {
		if (from == s && !t.From.names(s)) || (to == s && !t.To.names(s)) {
			return false
		}
	}
	return t.From.match(from) && t.To.match(to)
}

func (e *Engine) isDisabled(i int) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.disabled[i]
}

func (e *Engine) run(ctx context.Context, i int, r Rule, tr Trace) {
	tr.Rule, tr.Name, tr.StartedAt = i, r.Name, e.opts.Clock.Now()
	if e.loopy(i, tr.StartedAt) {
		tr.Result, tr.FinishedAt = ResultDisabledByLoops, tr.StartedAt
		e.opts.Logger.Warn("automation disabled by loop protection", "automation", r.Name)
		e.record(tr)
		return
	}
	tr.Result = ResultCompleted
	for j, a := range r.Actions {
		step := Step{Path: fmt.Sprintf("actions/%d", j), StartedAt: e.opts.Clock.Now(), Result: "ok"}
		_, err := e.opts.Service.Command(service.WithSource(ctx, service.Source{Kind: "automation", ID: r.Name}), a.Entity, a.Command, a.Params)
		step.FinishedAt = e.opts.Clock.Now()
		if err != nil {
			step.Result = service.CodeOf(err)
		}
		tr.Steps = append(tr.Steps, step)
		if err != nil && !a.ContinueOnError {
			tr.Result = ResultStoppedOnError
			break
		}
	}
	tr.FinishedAt = e.opts.Clock.Now()
	e.opts.Logger.Info("automation ran", "automation", r.Name, "result", tr.Result, "entity", tr.Entity, "to", tr.To)
	e.record(tr)
}

// loopy records a run and reports whether the rule just crossed the limit.
func (e *Engine) loopy(i int, now time.Time) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	keep := e.runs[i][:0]
	for _, t := range e.runs[i] {
		if now.Sub(t) < loopWindow {
			keep = append(keep, t)
		}
	}
	e.runs[i] = append(keep, now)
	if len(e.runs[i]) > loopRuns {
		e.disabled[i] = true
		return true
	}
	return false
}

func (e *Engine) record(tr Trace) {
	e.mu.Lock()
	e.traces[tr.Rule] = tr
	e.mu.Unlock()
	if e.opts.OnTrace != nil {
		e.opts.OnTrace(tr)
	}
}

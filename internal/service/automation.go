package service

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Automation events. automation_run is the WS topic of the same name
// (ws-protocol §3.2); automation_changed is internal, for the engine.
const (
	EventAutomationRun     = "automation_run"
	EventAutomationChanged = "automation_changed"
)

// Automation is a saved automation (api/openapi.yaml AutomationRecord).
type Automation struct {
	ID         string
	Raw        json.RawMessage
	Doc        rules.Automation
	Problems   []rules.Problem
	Running    bool
	LastRunAt  time.Time // zero if it never ran
	LastResult string
	Created    time.Time
	Updated    time.Time
}

// AutomationRunner runs automations; the engine implements it.
type AutomationRunner interface {
	// Start starts a manual run (rule-format §6.6) and returns its ID.
	Start(id string, checkConditions bool) (string, error)
	// Running reports whether an automation has a run in progress.
	Running(id string) bool
}

type automations struct {
	mu     sync.Mutex
	all    map[string]store.DocRow
	traces map[string]json.RawMessage
	runner AutomationRunner
}

// traceHead is the part of a trace the records show.
type traceHead struct {
	StartedAt time.Time `json:"started_at"`
	Result    string    `json:"result"`
}

// SetAutomationRunner connects the engine.
func (s *Service) SetAutomationRunner(r AutomationRunner) {
	s.autos.mu.Lock()
	s.autos.runner = r
	s.autos.mu.Unlock()
}

// LoadAutomations reads the saved automations and traces. Call it once
// before serving.
func (s *Service) LoadAutomations(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Docs(ctx, store.Automations)
	if err != nil {
		return err
	}
	traces, err := s.db.Traces(ctx)
	if err != nil {
		return err
	}
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	for _, r := range rows {
		s.autos.all[r.ID] = r
	}
	s.autos.traces = traces
	return nil
}

// shape parses saved documents, which were checked when saved.
var shape = rules.ShapeOnly(func(string, string, map[string]any) *rules.Problem { return nil })

func (s *Service) automationView(r store.DocRow, trace json.RawMessage, runner AutomationRunner) Automation {
	doc, _ := rules.ParseAutomation(r.Doc, shape)
	a := Automation{ID: r.ID, Raw: r.Doc, Doc: doc, Created: r.Created, Updated: r.Updated}
	for id, path := range doc.Entities() {
		if _, ok := s.reg.Entity(id); !ok {
			a.Problems = append(a.Problems, rules.Problem{Path: path, Code: CodeEntityNotFound, Message: id + " no longer exists"})
		}
	}
	for id, path := range doc.Scenes() {
		if _, ok := s.Scene(id); !ok {
			a.Problems = append(a.Problems, rules.Problem{Path: path, Code: rules.CodeSceneNotFound, Message: id + " no longer exists"})
		}
	}
	slices.SortFunc(a.Problems, func(x, y rules.Problem) int { return strings.Compare(x.Path, y.Path) })
	var head traceHead
	if json.Unmarshal(trace, &head) == nil {
		a.LastRunAt, a.LastResult = head.StartedAt, head.Result
	}
	if runner != nil {
		a.Running = runner.Running(r.ID)
	}
	return a
}

// Automations returns every automation, by ID.
func (s *Service) Automations() []Automation {
	s.autos.mu.Lock()
	rows := make([]store.DocRow, 0, len(s.autos.all))
	for _, r := range s.autos.all {
		rows = append(rows, r)
	}
	traces, runner := s.autos.traces, s.autos.runner
	s.autos.mu.Unlock()
	slices.SortFunc(rows, func(a, b store.DocRow) int { return strings.Compare(a.ID, b.ID) })
	out := make([]Automation, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.automationView(r, traces[r.ID], runner))
	}
	return out
}

// Automation returns one automation.
func (s *Service) Automation(id string) (Automation, bool) {
	s.autos.mu.Lock()
	r, ok := s.autos.all[id]
	trace, runner := s.autos.traces[id], s.autos.runner
	s.autos.mu.Unlock()
	if !ok {
		return Automation{}, false
	}
	return s.automationView(r, trace, runner), true
}

// ValidateAutomation checks a document without saving it (the editor).
func (s *Service) ValidateAutomation(ctx context.Context, raw json.RawMessage) ([]rules.Problem, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	_, problems := rules.ParseAutomation(raw, checker{s})
	return problems, nil
}

// CreateAutomation saves a new automation.
func (s *Service) CreateAutomation(ctx context.Context, raw json.RawMessage) (Automation, error) {
	return s.saveAutomation(ctx, "", raw)
}

// ReplaceAutomation replaces an automation's document.
func (s *Service) ReplaceAutomation(ctx context.Context, id string, raw json.RawMessage) (Automation, error) {
	return s.saveAutomation(ctx, id, raw)
}

func (s *Service) saveAutomation(ctx context.Context, id string, raw json.RawMessage) (Automation, error) {
	if err := requireAdmin(ctx); err != nil {
		return Automation{}, err
	}
	if s.db == nil {
		return Automation{}, errorf(CodeInternal, "automations are not available")
	}
	if _, problems := rules.ParseAutomation(raw, checker{s}); len(problems) > 0 {
		return Automation{}, invalidDoc(problems)
	}
	return s.putAutomation(ctx, id, compact(raw))
}

func (s *Service) putAutomation(ctx context.Context, id string, raw json.RawMessage) (Automation, error) {
	s.autos.mu.Lock()
	now := s.clk.Now()
	row := store.DocRow{ID: id, Doc: raw, Version: 1, Created: now, Updated: now}
	if id == "" {
		row.ID = ids.New("aut_", now)
	} else {
		cur, ok := s.autos.all[id]
		if !ok {
			s.autos.mu.Unlock()
			return Automation{}, errorf(CodeNotFound, "no such automation")
		}
		row.Created = cur.Created
	}
	if err := s.db.PutDoc(ctx, store.Automations, row); err != nil {
		s.autos.mu.Unlock()
		return Automation{}, &Error{Code: CodeInternal, Detail: "saving the automation failed", Err: err}
	}
	s.autos.all[row.ID] = row
	s.autos.mu.Unlock()
	s.states.Publish(state.Event{Type: EventAutomationChanged, Data: map[string]any{"automation_id": row.ID}})
	a, _ := s.Automation(row.ID)
	return a, nil
}

// SetAutomationEnabled turns an automation on or off.
func (s *Service) SetAutomationEnabled(ctx context.Context, id string, enabled bool) (Automation, error) {
	if err := requireAdmin(ctx); err != nil {
		return Automation{}, err
	}
	s.autos.mu.Lock()
	r, ok := s.autos.all[id]
	s.autos.mu.Unlock()
	if !ok {
		return Automation{}, errorf(CodeNotFound, "no such automation")
	}
	var doc map[string]json.RawMessage
	_ = json.Unmarshal(r.Doc, &doc) // a saved document is an object
	doc["enabled"], _ = json.Marshal(enabled)
	raw, _ := json.Marshal(doc) // decoded JSON always marshals
	return s.putAutomation(ctx, id, raw)
}

// DeleteAutomation deletes an automation and its trace; a run in progress
// is cancelled by the engine.
func (s *Service) DeleteAutomation(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	if _, ok := s.autos.all[id]; !ok {
		return errorf(CodeNotFound, "no such automation")
	}
	if err := s.db.DeleteDoc(ctx, store.Automations, id); err != nil {
		return &Error{Code: CodeInternal, Detail: "deleting the automation failed", Err: err}
	}
	delete(s.autos.all, id)
	delete(s.autos.traces, id)
	s.states.Publish(state.Event{Type: EventAutomationChanged, Data: map[string]any{"automation_id": id, "deleted": true}})
	return nil
}

// RunAutomation starts a manual run (rule-format §6.6).
func (s *Service) RunAutomation(ctx context.Context, id string, checkConditions bool) (string, error) {
	s.autos.mu.Lock()
	_, ok := s.autos.all[id]
	runner := s.autos.runner
	s.autos.mu.Unlock()
	if !ok {
		return "", errorf(CodeNotFound, "no such automation")
	}
	if runner == nil {
		return "", errorf(CodeInternal, "the automation engine is not running")
	}
	return runner.Start(id, checkConditions)
}

// AutomationTrace returns the trace of an automation's last run.
func (s *Service) AutomationTrace(id string) (json.RawMessage, bool) {
	s.autos.mu.Lock()
	defer s.autos.mu.Unlock()
	t, ok := s.autos.traces[id]
	return t, ok
}

// RunStarted publishes an automation_run started event.
func (s *Service) RunStarted(id, runID string) {
	s.states.Publish(state.Event{Type: EventAutomationRun, Data: map[string]any{
		"automation_id": id, "run_id": runID, "phase": "started"}})
}

// RunFinished saves a run's trace (one write per run) and publishes an
// automation_run finished event.
func (s *Service) RunFinished(ctx context.Context, id, runID string, trace json.RawMessage) {
	var head traceHead
	_ = json.Unmarshal(trace, &head) // the engine's own JSON
	s.autos.mu.Lock()
	_, ok := s.autos.all[id]
	if ok {
		s.autos.traces[id] = trace
	}
	s.autos.mu.Unlock()
	if !ok {
		return // deleted meanwhile
	}
	if s.db != nil {
		if err := s.db.PutTrace(ctx, id, trace); err != nil {
			s.log.Warn("trace not saved", "automation", id, "err", err)
		}
	}
	s.states.Publish(state.Event{Type: EventAutomationRun, Data: map[string]any{
		"automation_id": id, "run_id": runID, "phase": "finished", "result": head.Result}})
}

// ImportAutomations saves the documents of the M1 rule file (decision
// 0011). A document that references an entity or scene that doesn't exist
// (yet) is saved and shows it as a problem (rule-format §6.5); one with any
// other error is logged and skipped. It returns how many were saved.
func (s *Service) ImportAutomations(ctx context.Context, docs []json.RawMessage) int {
	if s.db == nil {
		return 0
	}
	n := 0
	for i, raw := range docs {
		_, problems := rules.ParseAutomation(raw, checker{s})
		problems = slices.DeleteFunc(problems, func(p rules.Problem) bool {
			return p.Code == CodeEntityNotFound || p.Code == rules.CodeSceneNotFound
		})
		if len(problems) > 0 {
			s.log.Warn("automation not imported", "index", i, "path", problems[0].Path, "problem", problems[0].Message)
			continue
		}
		if _, err := s.putAutomation(ctx, "", compact(raw)); err != nil {
			s.log.Warn("automation not imported", "index", i, "err", err)
			continue
		}
		n++
	}
	return n
}

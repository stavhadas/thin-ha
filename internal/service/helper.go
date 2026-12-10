package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Timer helper states and events (entity-model §4.10).
const (
	TimerIdle      = "idle"
	TimerActive    = "active"
	TimerPaused    = "paused"
	TimerFinished  = "finished"
	TimerCancelled = "cancelled"
	// EventHelper is the bus event of a timer's finished or cancelled
	// (Data: map with event_type); event triggers on timers use it.
	EventHelper = "helper_event"
	// CodeSlugTaken is the conflict when a helper's entity ID exists.
	CodeSlugTaken = "slug_taken"
	// CodeAlreadyRunning refuses a manual run of a running single-mode
	// automation (rule-format §6.6).
	CodeAlreadyRunning = "already_running"
)

// Helper is a saved helper (api/openapi.yaml HelperRecord).
type Helper struct {
	EntityID string
	Raw      json.RawMessage
	Doc      rules.Helper
	Created  time.Time
	Updated  time.Time
}

// helperRun is a helper's runtime state.
type helperRun struct {
	doc     rules.Helper
	row     store.HelperRow
	state   string        // toggle: on/off; timer: idle/active/paused
	length  time.Duration // timer: the current or last run's duration
	left    time.Duration // timer: remaining when paused
	finish  time.Time     // timer: when active
	pending clock.Timer
}

// savedHelperState is what is stored in helpers.state.
type savedHelperState struct {
	State    string    `json:"state"`
	Duration string    `json:"duration,omitempty"`
	Left     string    `json:"remaining,omitempty"`
	Finish   time.Time `json:"finishes_at,omitzero"`
}

type helpers struct {
	mu  sync.Mutex
	all map[string]*helperRun
}

// FormatDuration writes a duration as the documents do: 1h30m, 45s, 0s.
func FormatDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d <= 0 {
		return "0s"
	}
	var b strings.Builder
	if h := d / time.Hour; h > 0 {
		fmt.Fprintf(&b, "%dh", h)
	}
	if m := d % time.Hour / time.Minute; m > 0 {
		fmt.Fprintf(&b, "%dm", m)
	}
	if s := d % time.Minute / time.Second; s > 0 {
		fmt.Fprintf(&b, "%ds", s)
	}
	return b.String()
}

// LoadHelpers reads the saved helpers, creates their entities and restores
// their states (rule-format §8, §6.2). Call it once before serving.
func (s *Service) LoadHelpers(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Helpers(ctx)
	if err != nil {
		return err
	}
	for _, row := range rows {
		doc, problems := rules.ParseHelper(row.Config)
		if len(problems) > 0 {
			s.log.Error("helper unreadable", "helper", row.EntityID, "problem", problems[0].Message)
			continue
		}
		if _, ok := s.reg.Entity(row.EntityID); !ok {
			if err := s.reg.AddLocalEntity(ctx, registry.Entity{ID: row.EntityID, Domain: doc.Type, Property: doc.Slug, Name: doc.Name}); err != nil {
				return err
			}
		}
		h := &helperRun{doc: doc, row: row}
		var saved savedHelperState
		_ = json.Unmarshal(row.State, &saved) // nil or a saved state
		s.restoreHelper(ctx, h, saved)
		s.helpers.mu.Lock()
		s.helpers.all[row.EntityID] = h
		s.helpers.mu.Unlock()
		s.ensureLocal(row.EntityID)
		s.publishHelper(ctx, h)
	}
	return nil
}

// ensureLocal adds the state of a device-less entity.
func (s *Service) ensureLocal(id string) {
	s.mu.Lock()
	s.known[id] = true
	s.mu.Unlock()
	s.states.Ensure(id, true)
	s.states.SetAvailable(id, true)
}

func (s *Service) restoreHelper(ctx context.Context, h *helperRun, saved savedHelperState) {
	switch h.doc.Type {
	case rules.HelperToggle:
		h.state = "off"
		switch {
		case h.doc.Initial == "on" || h.doc.Initial == "off":
			h.state = h.doc.Initial
		case saved.State == "on":
			h.state = "on"
		}
	case rules.HelperTimer:
		h.state = TimerIdle
		h.length, _ = rules.ParseDuration(saved.Duration, false)
		if !h.doc.Restore {
			break
		}
		switch saved.State {
		case TimerPaused:
			h.state = TimerPaused
			h.left, _ = rules.ParseDuration(saved.Left, false)
		case TimerActive:
			wait, drop := scheduler.Restore(s.clk.Now(), saved.Finish)
			if drop {
				break // ran out long ago: back to idle, without firing
			}
			h.state, h.finish = TimerActive, s.clk.Now().Add(wait)
			s.armTimer(ctx, h, wait)
		}
	}
}

// Helpers returns every helper, by entity ID.
func (s *Service) Helpers() []Helper {
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	out := make([]Helper, 0, len(s.helpers.all))
	for id, h := range s.helpers.all {
		out = append(out, Helper{EntityID: id, Raw: h.row.Config, Doc: h.doc, Created: h.row.Created, Updated: h.row.Updated})
	}
	slices.SortFunc(out, func(a, b Helper) int { return strings.Compare(a.EntityID, b.EntityID) })
	return out
}

// Helper returns one helper.
func (s *Service) Helper(id string) (Helper, bool) {
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	h, ok := s.helpers.all[id]
	if !ok {
		return Helper{}, false
	}
	return Helper{EntityID: id, Raw: h.row.Config, Doc: h.doc, Created: h.row.Created, Updated: h.row.Updated}, true
}

func invalidDoc(problems []rules.Problem) error {
	fields := make([]FieldError, 0, len(problems))
	for _, p := range problems {
		fields = append(fields, FieldError{Path: p.Path, Code: p.Code, Message: p.Message})
	}
	return &Error{Code: CodeValidation, Detail: problems[0].Message, Fields: fields}
}

// CreateHelper creates a toggle or timer helper and its entity.
func (s *Service) CreateHelper(ctx context.Context, raw json.RawMessage) (Helper, error) {
	if err := requireAdmin(ctx); err != nil {
		return Helper{}, err
	}
	if s.db == nil {
		return Helper{}, errorf(CodeInternal, "helpers are not available")
	}
	doc, problems := rules.ParseHelper(raw)
	if len(problems) > 0 {
		return Helper{}, invalidDoc(problems)
	}
	id := doc.EntityID()
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	if _, ok := s.reg.Entity(id); ok {
		return Helper{}, errorf(CodeSlugTaken, "%s already exists", id)
	}
	now := s.clk.Now()
	row := store.HelperRow{EntityID: id, Config: compact(raw), Created: now, Updated: now}
	if err := s.db.PutHelper(ctx, row); err != nil {
		return Helper{}, &Error{Code: CodeInternal, Detail: "saving the helper failed", Err: err}
	}
	if err := s.reg.AddLocalEntity(ctx, registry.Entity{ID: id, Domain: doc.Type, Property: doc.Slug, Name: doc.Name}); err != nil {
		_ = s.db.DeleteHelper(ctx, id)
		return Helper{}, &Error{Code: CodeInternal, Detail: "saving the helper failed", Err: err}
	}
	h := &helperRun{doc: doc, row: row, state: "off"}
	if doc.Type == rules.HelperTimer {
		h.state = TimerIdle
	} else if doc.Initial == "on" {
		h.state = "on"
	}
	s.helpers.all[id] = h
	s.ensureLocal(id)
	s.publishHelperLocked(ctx, h)
	if v, ok := s.Entity(id); ok {
		s.states.Publish(state.Event{Type: EventEntityAdded, EntityID: id, Data: v})
	}
	return Helper{EntityID: id, Raw: row.Config, Doc: doc, Created: now, Updated: now}, nil
}

// HelperPatch changes a helper's config; type and slug never change.
type HelperPatch struct {
	Name            *string
	Initial         *string
	DefaultDuration *string
	Restore         *bool
}

// UpdateHelper changes a helper's config.
func (s *Service) UpdateHelper(ctx context.Context, id string, p HelperPatch) (Helper, error) {
	if err := requireAdmin(ctx); err != nil {
		return Helper{}, err
	}
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	h, ok := s.helpers.all[id]
	if !ok {
		return Helper{}, errorf(CodeNotFound, "no such helper")
	}
	var doc map[string]any
	_ = json.Unmarshal(h.row.Config, &doc) // a saved config is an object
	set := func(key string, v any, ok bool) {
		if ok {
			doc[key] = v
		}
	}
	set("name", deref(p.Name), p.Name != nil)
	if p.Initial != nil || p.DefaultDuration != nil || p.Restore != nil {
		if h.doc.Type == rules.HelperToggle && (p.DefaultDuration != nil || p.Restore != nil) ||
			h.doc.Type == rules.HelperTimer && p.Initial != nil {
			return Helper{}, invalid("", "type", "that setting is for the other kind of helper")
		}
	}
	set("initial", deref(p.Initial), p.Initial != nil)
	set("default_duration", deref(p.DefaultDuration), p.DefaultDuration != nil)
	if p.Restore != nil {
		doc["restore"] = *p.Restore
	}
	raw, _ := json.Marshal(doc) // decoded JSON always marshals
	parsed, problems := rules.ParseHelper(raw)
	if len(problems) > 0 {
		return Helper{}, invalidDoc(problems)
	}
	row := h.row
	row.Config, row.Updated = raw, s.clk.Now()
	if err := s.db.PutHelper(ctx, row); err != nil {
		return Helper{}, &Error{Code: CodeInternal, Detail: "saving the helper failed", Err: err}
	}
	h.row, h.doc = row, parsed
	if p.Name != nil {
		name := parsed.Name
		if _, err := s.reg.UpdateEntity(ctx, id, registry.EntityPatch{Name: &name}); err == nil {
			s.publishEntities(id)
		}
	}
	return Helper{EntityID: id, Raw: row.Config, Doc: parsed, Created: row.Created, Updated: row.Updated}, nil
}

func deref[T any](p *T) any {
	if p == nil {
		return nil
	}
	return *p
}

// DeleteHelper deletes a helper and its entity.
func (s *Service) DeleteHelper(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	s.helpers.mu.Lock()
	h, ok := s.helpers.all[id]
	if ok && h.pending != nil {
		h.pending.Stop()
	}
	delete(s.helpers.all, id)
	s.helpers.mu.Unlock()
	if !ok {
		return errorf(CodeNotFound, "no such helper")
	}
	if err := s.db.DeleteHelper(ctx, id); err != nil {
		return &Error{Code: CodeInternal, Detail: "deleting the helper failed", Err: err}
	}
	if err := s.reg.RemoveLocalEntity(ctx, id); err != nil && !errors.Is(err, registry.ErrNotFound) {
		return &Error{Code: CodeInternal, Detail: "deleting the helper failed", Err: err}
	}
	s.mu.Lock()
	delete(s.known, id)
	s.mu.Unlock()
	s.states.Remove(id)
	s.states.Publish(state.Event{Type: EventEntityRemoved, EntityID: id, Data: map[string]any{"entity_id": id}})
	s.linksChanged(id)
	return nil
}

// helperCommand runs a toggle or timer command (entity-model §4.9, §4.10).
// params are already validated.
func (s *Service) helperCommand(ctx context.Context, id, name string, params map[string]any) error {
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	h, ok := s.helpers.all[id]
	if !ok {
		return errorf(CodeEntityUnavailable, "%s is not set up", id)
	}
	switch name {
	case "turn_on":
		h.state = "on"
	case "turn_off":
		h.state = "off"
	case "toggle":
		h.state = map[string]string{"on": "off", "off": "on"}[h.state]
	case "start":
		s.stopTimer(h)
		v, given := params["duration"].(string)
		switch {
		case given:
			h.length, _ = rules.ParseDuration(v, false)
			h.left = h.length
		case h.state == TimerPaused:
			// resume with what was left
		default:
			h.length, h.left = h.doc.DefaultDuration, h.doc.DefaultDuration
		}
		h.state, h.finish = TimerActive, s.clk.Now().Add(h.left)
		s.armTimer(ctx, h, h.left)
	case "pause":
		if h.state != TimerActive {
			return nil
		}
		s.stopTimer(h)
		h.state, h.left = TimerPaused, h.finish.Sub(s.clk.Now())
	case "cancel":
		if h.state == TimerIdle {
			return nil
		}
		s.stopTimer(h)
		h.state = TimerIdle
		s.states.Publish(state.Event{Type: EventHelper, EntityID: id, Data: map[string]any{"event_type": TimerCancelled}})
	}
	s.publishHelperLocked(ctx, h)
	return nil
}

func (s *Service) stopTimer(h *helperRun) {
	if h.pending != nil {
		h.pending.Stop()
		h.pending = nil
	}
}

// armTimer finishes an active timer after d.
func (s *Service) armTimer(ctx context.Context, h *helperRun, d time.Duration) {
	id := h.doc.EntityID()
	finish := h.finish
	h.pending = s.clk.AfterFunc(d, func() {
		s.helpers.mu.Lock()
		defer s.helpers.mu.Unlock()
		cur, ok := s.helpers.all[id]
		if !ok || cur != h || h.state != TimerActive || !h.finish.Equal(finish) {
			return // cancelled, restarted or deleted meanwhile
		}
		h.state, h.pending = TimerIdle, nil
		s.publishHelperLocked(context.WithoutCancel(ctx), h)
		s.states.Publish(state.Event{Type: EventHelper, EntityID: id, Data: map[string]any{"event_type": TimerFinished}})
	})
}

func (s *Service) publishHelper(ctx context.Context, h *helperRun) {
	s.helpers.mu.Lock()
	defer s.helpers.mu.Unlock()
	s.publishHelperLocked(ctx, h)
}

// publishHelperLocked applies a helper's state to the state store and saves
// it. The caller holds helpers.mu.
func (s *Service) publishHelperLocked(ctx context.Context, h *helperRun) {
	id := h.doc.EntityID()
	attrs := map[string]any{}
	saved := savedHelperState{State: h.state}
	if h.doc.Type == rules.HelperTimer {
		if h.length > 0 {
			attrs["duration"] = FormatDuration(h.length)
			saved.Duration = attrs["duration"].(string)
		}
		switch h.state {
		case TimerActive:
			attrs["remaining"] = FormatDuration(h.finish.Sub(s.clk.Now()))
			attrs["finishes_at"] = h.finish.UTC().Format("2006-01-02T15:04:05.000Z")
			saved.Finish = h.finish
		case TimerPaused:
			attrs["remaining"] = FormatDuration(h.left)
			saved.Left = attrs["remaining"].(string)
		}
	}
	s.states.Apply(id, h.state, attrs)
	raw, _ := json.Marshal(saved) // always marshals
	if err := s.db.SetHelperState(ctx, id, raw); err != nil {
		s.log.Warn("helper state not saved", "helper", id, "err", err)
	}
}

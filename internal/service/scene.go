package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Scene is a saved scene (api/openapi.yaml SceneRecord).
type Scene struct {
	ID       string
	Raw      json.RawMessage
	Doc      rules.Scene
	Problems []rules.Problem
	Created  time.Time
	Updated  time.Time
}

type scenes struct {
	mu  sync.Mutex
	all map[string]store.DocRow
}

// checker answers the server checks of documents from the registry.
type checker struct{ s *Service }

func (c checker) Entity(id string) (string, map[string]any, bool) {
	e, ok := c.s.reg.Entity(id)
	if !ok {
		return "", nil, false
	}
	return e.Domain, capabilities(e.Capabilities), true
}

func (c checker) Scene(id string) bool {
	c.s.scenes.mu.Lock()
	defer c.s.scenes.mu.Unlock()
	_, ok := c.s.scenes.all[id]
	return ok
}

func (checker) Command(domain, name string, params, attrs map[string]any) *rules.Problem {
	return CheckCommand(domain, name, params, attrs)
}

// LoadScenes reads the saved scenes. Call it once before serving.
func (s *Service) LoadScenes(ctx context.Context) error {
	if s.db == nil {
		return nil
	}
	rows, err := s.db.Docs(ctx, store.Scenes)
	if err != nil {
		return err
	}
	s.scenes.mu.Lock()
	defer s.scenes.mu.Unlock()
	for _, r := range rows {
		s.scenes.all[r.ID] = r
	}
	return nil
}

func (s *Service) sceneView(r store.DocRow) Scene {
	doc, _ := rules.ParseScene(r.Doc, rules.ShapeOnly(func(string, string, map[string]any) *rules.Problem { return nil }))
	sc := Scene{ID: r.ID, Raw: r.Doc, Doc: doc, Created: r.Created, Updated: r.Updated}
	for i, t := range doc.Targets {
		if _, ok := s.reg.Entity(t.Entity); !ok {
			sc.Problems = append(sc.Problems, rules.Problem{Path: fmt.Sprintf("/targets/%d/entity", i), Code: CodeEntityNotFound,
				Message: t.Entity + " no longer exists"})
		}
	}
	return sc
}

// Scenes returns every scene, by ID.
func (s *Service) Scenes() []Scene {
	s.scenes.mu.Lock()
	rows := make([]store.DocRow, 0, len(s.scenes.all))
	for _, r := range s.scenes.all {
		rows = append(rows, r)
	}
	s.scenes.mu.Unlock()
	slices.SortFunc(rows, func(a, b store.DocRow) int { return strings.Compare(a.ID, b.ID) })
	out := make([]Scene, 0, len(rows))
	for _, r := range rows {
		out = append(out, s.sceneView(r))
	}
	return out
}

// Scene returns one scene.
func (s *Service) Scene(id string) (Scene, bool) {
	s.scenes.mu.Lock()
	r, ok := s.scenes.all[id]
	s.scenes.mu.Unlock()
	if !ok {
		return Scene{}, false
	}
	return s.sceneView(r), true
}

// CreateScene saves a new scene.
func (s *Service) CreateScene(ctx context.Context, raw json.RawMessage) (Scene, error) {
	return s.saveScene(ctx, "", raw)
}

// ReplaceScene replaces a scene's document.
func (s *Service) ReplaceScene(ctx context.Context, id string, raw json.RawMessage) (Scene, error) {
	return s.saveScene(ctx, id, raw)
}

func (s *Service) saveScene(ctx context.Context, id string, raw json.RawMessage) (Scene, error) {
	if err := requireAdmin(ctx); err != nil {
		return Scene{}, err
	}
	if s.db == nil {
		return Scene{}, errorf(CodeInternal, "scenes are not available")
	}
	if _, problems := rules.ParseScene(raw, checker{s}); len(problems) > 0 {
		return Scene{}, invalidDoc(problems)
	}
	s.scenes.mu.Lock()
	defer s.scenes.mu.Unlock()
	now := s.clk.Now()
	row := store.DocRow{ID: id, Doc: compact(raw), Version: 1, Created: now, Updated: now}
	if id == "" {
		row.ID = ids.New("scn_", now)
	} else {
		cur, ok := s.scenes.all[id]
		if !ok {
			return Scene{}, errorf(CodeNotFound, "no such scene")
		}
		row.Created = cur.Created
	}
	if err := s.db.PutDoc(ctx, store.Scenes, row); err != nil {
		return Scene{}, &Error{Code: CodeInternal, Detail: "saving the scene failed", Err: err}
	}
	s.scenes.all[row.ID] = row
	return s.sceneView(row), nil
}

// DeleteScene deletes a scene.
func (s *Service) DeleteScene(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	s.scenes.mu.Lock()
	defer s.scenes.mu.Unlock()
	if _, ok := s.scenes.all[id]; !ok {
		return errorf(CodeNotFound, "no such scene")
	}
	if err := s.db.DeleteDoc(ctx, store.Scenes, id); err != nil {
		return &Error{Code: CodeInternal, Detail: "deleting the scene failed", Err: err}
	}
	delete(s.scenes.all, id)
	return nil
}

// compact re-encodes a checked document without its whitespace.
func compact(raw json.RawMessage) json.RawMessage {
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	out, _ := json.Marshal(v) // decoded JSON always marshals
	return out
}

// Skipped is an entity a capture left out, and why.
type Skipped struct {
	EntityID string
	Reason   string // unavailable, no_commands, lock_not_captured, entity_not_found
}

// CaptureScene builds a scene document from the current states of
// entities (rule-format §7). It is not saved.
func (s *Service) CaptureScene(ctx context.Context, name string, entityIDs []string) (json.RawMessage, []Skipped, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, nil, err
	}
	name, err := checkName(name)
	if err != nil {
		return nil, nil, err
	}
	var targets []map[string]any
	var skipped []Skipped
	for _, id := range entityIDs {
		e, ok := s.Entity(id)
		switch {
		case !ok:
			skipped = append(skipped, Skipped{id, CodeEntityNotFound})
			continue
		case e.Domain == "lock":
			skipped = append(skipped, Skipped{id, "lock_not_captured"})
			continue
		case !e.Available:
			skipped = append(skipped, Skipped{id, "unavailable"})
			continue
		}
		t := capture(e)
		if t == nil {
			skipped = append(skipped, Skipped{id, "no_commands"})
			continue
		}
		targets = append(targets, t...)
	}
	if len(targets) == 0 {
		return nil, skipped, invalid("/entity_ids", "nothing_captured", "none of these entities can be captured")
	}
	doc, _ := json.Marshal(map[string]any{"version": 1, "name": name, "targets": targets}) // always marshals
	return doc, skipped, nil
}

// capture maps an entity's state to the commands that bring it back.
func capture(e Entity) []map[string]any {
	a := e.Attributes
	cmd := func(name string, params map[string]any) map[string]any {
		t := map[string]any{"entity": e.ID, "command": name}
		if len(params) > 0 {
			t["params"] = params
		}
		return t
	}
	switch e.Domain {
	case "light":
		if e.State != "on" {
			return []map[string]any{cmd("turn_off", nil)}
		}
		p := map[string]any{}
		if b, ok := a["brightness_pct"]; ok {
			p["brightness_pct"] = b
		}
		switch a["color_mode"] {
		case "color_temp":
			if k, ok := a["color_temp_kelvin"]; ok {
				p["color_temp_kelvin"] = k
			}
		case "rgb":
			if c, ok := a["rgb"]; ok {
				p["rgb"] = c
			}
		}
		return []map[string]any{cmd("turn_on", p)}
	case "switch", "toggle":
		if e.State == "on" {
			return []map[string]any{cmd("turn_on", nil)}
		}
		return []map[string]any{cmd("turn_off", nil)}
	case "cover":
		if b, _ := a["supports_position"].(bool); b {
			if p, ok := a["position"]; ok {
				return []map[string]any{cmd("set_position", map[string]any{"position": p})}
			}
		}
		if e.State == "closed" || e.State == "closing" {
			return []map[string]any{cmd("close", nil)}
		}
		return []map[string]any{cmd("open", nil)}
	case "climate":
		mode, _ := e.State.(string)
		out := []map[string]any{cmd("set_mode", map[string]any{"mode": mode})}
		if mode == "off" {
			return out
		}
		if t := a["target_temperature"]; t != nil {
			out = append(out, cmd("set_temperature", map[string]any{"temperature": t}))
		}
		for _, k := range []string{"fan_mode", "swing_mode", "swing_horizontal_mode"} {
			if v, ok := a[k].(string); ok && v != "" {
				out = append(out, cmd("set_"+k, map[string]any{k: v}))
			}
		}
		return out
	}
	return nil
}

// SceneFailure is a target that couldn't be dispatched.
type SceneFailure struct {
	EntityID string
	Err      error
}

// ApplyScene sends a scene's commands: different entities in parallel, the
// same entity in order (rule-format §7). It returns the failures.
func (s *Service) ApplyScene(ctx context.Context, id string) ([]SceneFailure, error) {
	sc, ok := s.Scene(id)
	if !ok {
		return nil, errorf(CodeNotFound, "no such scene")
	}
	if name, down := s.adapterDown(sc.Doc); down {
		return nil, notReady(name, nil)
	}
	byEntity := map[string][]rules.Target{}
	var order []string
	for _, t := range sc.Doc.Targets {
		if _, ok := byEntity[t.Entity]; !ok {
			order = append(order, t.Entity)
		}
		byEntity[t.Entity] = append(byEntity[t.Entity], t)
	}
	var mu sync.Mutex
	var failed []SceneFailure
	var wg sync.WaitGroup
	for _, entity := range order {
		wg.Go(func() {
			for _, t := range byEntity[entity] {
				if _, err := s.Command(ctx, t.Entity, t.Command, t.Params); err != nil {
					mu.Lock()
					failed = append(failed, SceneFailure{EntityID: t.Entity, Err: err})
					mu.Unlock()
					return
				}
			}
		})
	}
	wg.Wait()
	slices.SortFunc(failed, func(a, b SceneFailure) int { return strings.Compare(a.EntityID, b.EntityID) })
	return failed, nil
}

// adapterDown returns the adapter of a device target that isn't ready. A
// scene with targets on several adapters is still applied while one of
// them is ready; the others' targets fail one by one.
func (s *Service) adapterDown(sc rules.Scene) (string, bool) {
	down := ""
	for _, t := range sc.Targets {
		e, ok := s.reg.Entity(t.Entity)
		if !ok || e.DeviceID == "" {
			continue
		}
		d, _ := s.reg.Device(e.DeviceID)
		if s.adapterReady(d.Adapter) {
			return "", false
		}
		down = d.Adapter
	}
	return down, down != ""
}

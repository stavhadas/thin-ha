package service

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Link events (ws-protocol §4).
const (
	EventLinkAdded   = "link_added"
	EventLinkUpdated = "link_updated"
	EventLinkRemoved = "link_removed"
)

// Link limits (schemas/link.v1.json).
const (
	maxLinkEntities = 10
	maxLinkButtons  = 10
)

// LinkDomains are the domains a link keeps in sync (rule-format §11).
var LinkDomains = []string{"light", "switch", "toggle"}

// LinkStore keeps link documents (internal/store).
type LinkStore interface {
	Docs(ctx context.Context, k store.DocKind) ([]store.DocRow, error)
	PutDoc(ctx context.Context, k store.DocKind, r store.DocRow) error
	DeleteDoc(ctx context.Context, k store.DocKind, id string) error
}

// LinkDoc is a link document (schemas/link.v1.json).
type LinkDoc struct {
	Version  int          `json:"version"`
	Name     string       `json:"name"`
	Entities []string     `json:"entities"`
	Buttons  []LinkButton `json:"buttons,omitempty"`
}

// LinkButton is one button press that toggles a link.
type LinkButton struct {
	Entity    string `json:"entity"`
	EventType string `json:"event_type"`
}

// Problem is a broken reference in a saved document (rule-format §6.5).
type Problem struct {
	Code string
	Path string
}

// Link is a saved link (api/openapi.yaml LinkRecord).
type Link struct {
	ID       string
	Doc      LinkDoc
	Paused   bool // stopped by loop protection until saved again
	Problems []Problem
	Created  time.Time
	Updated  time.Time
}

type linkEntry struct {
	row    store.DocRow
	doc    LinkDoc
	paused bool
}

// LoadLinks reads the saved links. Call it once before serving.
func (s *Service) LoadLinks(ctx context.Context) error {
	if s.linkDB == nil {
		return nil
	}
	rows, err := s.linkDB.Docs(ctx, store.Links)
	if err != nil {
		return err
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	for _, r := range rows {
		var d LinkDoc
		if err := json.Unmarshal(r.Doc, &d); err != nil {
			s.log.Error("link unreadable", "link", r.ID, "err", err)
			continue
		}
		s.links[r.ID] = &linkEntry{row: r, doc: d}
	}
	return nil
}

// Links returns every link, by ID.
func (s *Service) Links() []Link {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	out := make([]Link, 0, len(s.links))
	for id := range s.links {
		out = append(out, s.linkView(id))
	}
	slices.SortFunc(out, func(a, b Link) int { return strings.Compare(a.ID, b.ID) })
	return out
}

// Link returns one link.
func (s *Service) Link(id string) (Link, bool) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	if _, ok := s.links[id]; !ok {
		return Link{}, false
	}
	return s.linkView(id), true
}

// linkView builds the API view of a link. The caller holds linkMu.
func (s *Service) linkView(id string) Link {
	e := s.links[id]
	l := Link{ID: id, Doc: e.doc, Paused: e.paused, Created: e.row.Created, Updated: e.row.Updated}
	for i, m := range e.doc.Entities {
		if _, ok := s.reg.Entity(m); !ok {
			l.Problems = append(l.Problems, Problem{Code: CodeEntityNotFound, Path: fmt.Sprintf("/entities/%d", i)})
		}
	}
	for i, b := range e.doc.Buttons {
		if _, ok := s.reg.Entity(b.Entity); !ok {
			l.Problems = append(l.Problems, Problem{Code: CodeEntityNotFound, Path: fmt.Sprintf("/buttons/%d/entity", i)})
		}
	}
	return l
}

// CreateLink saves a new link.
func (s *Service) CreateLink(ctx context.Context, d LinkDoc) (Link, error) {
	return s.saveLink(ctx, "", d)
}

// ReplaceLink replaces a link's document. Saving resumes a paused link.
func (s *Service) ReplaceLink(ctx context.Context, id string, d LinkDoc) (Link, error) {
	return s.saveLink(ctx, id, d)
}

func (s *Service) saveLink(ctx context.Context, id string, d LinkDoc) (Link, error) {
	if err := requireAdmin(ctx); err != nil {
		return Link{}, err
	}
	if s.linkDB == nil {
		return Link{}, errorf(CodeInternal, "links are not available")
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	now := s.clk.Now()
	row := store.DocRow{ID: id, Version: 1, Created: now, Updated: now}
	ev := EventLinkUpdated
	if id == "" {
		row.ID, ev = ids.New("lnk_", now), EventLinkAdded
	} else {
		cur, ok := s.links[id]
		if !ok {
			return Link{}, errorf(CodeNotFound, "no such link")
		}
		row.Created = cur.row.Created
	}
	d, err := s.checkLink(row.ID, d)
	if err != nil {
		return Link{}, err
	}
	row.Doc, _ = json.Marshal(d) // a LinkDoc always marshals
	if err := s.linkDB.PutDoc(ctx, store.Links, row); err != nil {
		return Link{}, &Error{Code: CodeInternal, Detail: "saving the link failed", Err: err}
	}
	s.links[row.ID] = &linkEntry{row: row, doc: d}
	l := s.linkView(row.ID)
	s.states.Publish(state.Event{Type: ev, Data: l})
	return l, nil
}

// DeleteLink deletes a link.
func (s *Service) DeleteLink(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	if s.linkDB == nil {
		return errorf(CodeInternal, "links are not available")
	}
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	if _, ok := s.links[id]; !ok {
		return errorf(CodeNotFound, "no such link")
	}
	if err := s.linkDB.DeleteDoc(ctx, store.Links, id); err != nil {
		return &Error{Code: CodeInternal, Detail: "deleting the link failed", Err: err}
	}
	delete(s.links, id)
	s.states.Publish(state.Event{Type: EventLinkRemoved, Data: map[string]any{"link_id": id}})
	return nil
}

// PauseLink stops a link after loop protection tripped (rule-format §11).
// It stays paused until it is saved again or the core restarts.
func (s *Service) PauseLink(id string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	e, ok := s.links[id]
	if !ok || e.paused {
		return
	}
	e.paused = true
	s.states.Publish(state.Event{Type: EventLinkUpdated, Data: s.linkView(id)})
}

// linksChanged sends link_updated for the links that name any of the
// entities, whose problems may have changed.
func (s *Service) linksChanged(entities ...string) {
	s.linkMu.Lock()
	defer s.linkMu.Unlock()
	for id, e := range s.links {
		if slices.ContainsFunc(entities, e.doc.names) {
			s.states.Publish(state.Event{Type: EventLinkUpdated, Data: s.linkView(id)})
		}
	}
}

func (d LinkDoc) names(entity string) bool {
	return slices.Contains(d.Entities, entity) ||
		slices.ContainsFunc(d.Buttons, func(b LinkButton) bool { return b.Entity == entity })
}

// checkLink applies the schema and the server checks of rule-format §11.
// self is the link being saved. The caller holds linkMu.
func (s *Service) checkLink(self string, d LinkDoc) (LinkDoc, error) {
	var fields []FieldError
	bad := func(path, code, format string, args ...any) {
		fields = append(fields, FieldError{Path: path, Code: code, Message: fmt.Sprintf(format, args...)})
	}
	if d.Version != 1 {
		bad("/version", "const", "version must be 1")
	}
	if name, err := checkName(d.Name); err != nil {
		bad("/name", "length", "the name must have 1 to 100 characters")
	} else {
		d.Name = name
	}
	switch {
	case len(d.Entities) == 0:
		bad("/entities", "min_items", "a link needs at least one device")
	case len(d.Entities) > maxLinkEntities:
		bad("/entities", "max_items", "a link can have at most %d devices", maxLinkEntities)
	}
	if len(d.Buttons) > maxLinkButtons {
		bad("/buttons", "max_items", "a link can have at most %d buttons", maxLinkButtons)
	}
	if len(d.Entities) == 1 && len(d.Buttons) == 0 {
		bad("/entities", "min_members", "a link needs two devices, or a device and a button")
	}
	for i, id := range d.Entities {
		path := fmt.Sprintf("/entities/%d", i)
		e, ok := s.reg.Entity(id)
		switch {
		case slices.Index(d.Entities, id) < i:
			bad(path, "unique", "%s is listed twice", id)
		case !ok:
			bad(path, CodeEntityNotFound, "%s does not exist", id)
		case !slices.Contains(LinkDomains, e.Domain):
			bad(path, "domain", "%s can't be linked; only lights, switches and toggles can", id)
		default:
			if other := s.linkOf(id); other != "" && other != self {
				bad(path, "already_linked", "%s is already in another link", id)
			}
		}
	}
	for i, b := range d.Buttons {
		path := fmt.Sprintf("/buttons/%d", i)
		e, ok := s.reg.Entity(b.Entity)
		switch {
		case !ok:
			bad(path+"/entity", CodeEntityNotFound, "%s does not exist", b.Entity)
		case e.Domain != "event":
			bad(path+"/entity", "domain", "%s is not a button", b.Entity)
		case !listed(capabilities(e.Capabilities)["event_types"], b.EventType):
			bad(path+"/event_type", "unknown_event_type", "%s doesn't send %q", b.Entity, b.EventType)
		case slices.Index(d.Buttons, b) < i:
			bad(path, "unique", "this press is listed twice")
		}
	}
	if len(fields) > 0 {
		return d, &Error{Code: CodeValidation, Detail: fields[0].Message, Fields: fields}
	}
	return d, nil
}

// linkOf returns the link an entity is a member of. The caller holds linkMu.
func (s *Service) linkOf(entity string) string {
	for id, e := range s.links {
		if slices.Contains(e.doc.Entities, entity) {
			return id
		}
	}
	return ""
}

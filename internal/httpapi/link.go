package httpapi

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/http"

	"github.com/stavhadas/thin-ha/internal/service"
)

func (s *Server) addLinks() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/links", RoleUser, s.listLinks},
		{http.MethodPost, "/links", RoleAdmin, s.createLink},
		{http.MethodGet, "/links/{link_id}", RoleUser, s.getLink},
		{http.MethodPut, "/links/{link_id}", RoleAdmin, s.replaceLink},
		{http.MethodDelete, "/links/{link_id}", RoleAdmin, s.deleteLink},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

// linkJSON is a LinkRecord.
func linkJSON(l service.Link) map[string]any {
	buttons := []map[string]any{}
	for _, b := range l.Doc.Buttons {
		buttons = append(buttons, map[string]any{"entity": b.Entity, "event_type": b.EventType})
	}
	doc := map[string]any{"version": l.Doc.Version, "name": l.Doc.Name, "entities": l.Doc.Entities, "buttons": buttons}
	out := map[string]any{"id": l.ID, "document": doc, "paused": l.Paused,
		"created_at": ts(l.Created), "updated_at": ts(l.Updated)}
	if len(l.Problems) > 0 {
		problems := []map[string]any{}
		for _, p := range l.Problems {
			problems = append(problems, map[string]any{"code": p.Code, "path": p.Path})
		}
		out["problems"] = problems
	}
	return out
}

// linkETag is a link's version (contracts.md §2.7): its document, when it
// was saved, and whether it is paused.
func linkETag(l service.Link) string {
	h := fnv.New64a()
	doc, _ := json.Marshal(l.Doc) // a LinkDoc always marshals
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%t", doc, l.Updated.UnixNano(), l.Paused)
	return fmt.Sprintf(`"%016x"`, h.Sum64())
}

func writeLink(w http.ResponseWriter, status int, l service.Link) {
	w.Header().Set("ETag", linkETag(l))
	writeJSON(w, status, linkJSON(l))
}

func (s *Server) listLinks(w http.ResponseWriter, _ *http.Request) {
	links := []map[string]any{}
	for _, l := range s.opts.Service.Links() {
		links = append(links, linkJSON(l))
	}
	writeJSON(w, http.StatusOK, map[string]any{"links": links})
}

func (s *Server) getLink(w http.ResponseWriter, r *http.Request) {
	l, ok := s.opts.Service.Link(r.PathValue("link_id"))
	if !ok {
		writeError(w, &service.Error{Code: service.CodeNotFound, Detail: "no such link"})
		return
	}
	writeLink(w, http.StatusOK, l)
}

func decodeLink(r *http.Request) (service.LinkDoc, error) {
	var d service.LinkDoc
	if err := decode(r, &d); err != nil {
		return d, bodyError("", "the body must be a link document (schemas/link.v1.json)")
	}
	return d, nil
}

func (s *Server) createLink(w http.ResponseWriter, r *http.Request) {
	d, err := decodeLink(r)
	var l service.Link
	if err == nil {
		l, err = s.opts.Service.CreateLink(r.Context(), d)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeLink(w, http.StatusCreated, l)
}

func (s *Server) replaceLink(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("link_id")
	cur, ok := s.opts.Service.Link(id)
	if !ok {
		writeError(w, &service.Error{Code: service.CodeNotFound, Detail: "no such link"})
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != linkETag(cur) {
		writeError(w, &service.Error{Code: service.CodeConflict, Detail: "the link changed; read it again"})
		return
	}
	d, err := decodeLink(r)
	var l service.Link
	if err == nil {
		l, err = s.opts.Service.ReplaceLink(r.Context(), id, d)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeLink(w, http.StatusOK, l)
}

func (s *Server) deleteLink(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteLink(r.Context(), r.PathValue("link_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

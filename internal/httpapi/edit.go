package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"

	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/service"
)

func (s *Server) addEdits() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodPost, "/areas", RoleAdmin, s.createArea},
		{http.MethodPut, "/areas/order", RoleAdmin, s.setAreaOrder},
		{http.MethodPatch, "/areas/{area_id}", RoleAdmin, s.updateArea},
		{http.MethodDelete, "/areas/{area_id}", RoleAdmin, s.deleteArea},
		{http.MethodPatch, "/devices/{device_id}", RoleAdmin, s.updateDevice},
		{http.MethodDelete, "/devices/{device_id}", RoleAdmin, s.removeDevice},
		{http.MethodPatch, "/entities/{entity_id}", RoleAdmin, s.updateEntity},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

func areaJSON(a registry.Area) map[string]any {
	return map[string]any{"id": a.ID, "name": a.Name, "order": a.Order}
}

// areaETag is an area's version (contracts.md §2.7).
func areaETag(a registry.Area) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s\x00%d", a.Name, a.Order)
	return fmt.Sprintf(`"%016x"`, h.Sum64())
}

func writeArea(w http.ResponseWriter, status int, a registry.Area) {
	w.Header().Set("ETag", areaETag(a))
	writeJSON(w, status, areaJSON(a))
}

func (s *Server) createArea(w http.ResponseWriter, r *http.Request) {
	f, err := fields(r)
	if err == nil {
		err = only(f, "name")
	}
	var name string
	if err == nil {
		err = requiredString(f, "name", &name)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	a, err := s.opts.Service.CreateArea(r.Context(), name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeArea(w, http.StatusCreated, a)
}

func (s *Server) updateArea(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("area_id")
	cur, ok := s.opts.Service.Area(id)
	if !ok {
		writeError(w, &service.Error{Code: service.CodeNotFound, Detail: "no such area"})
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != areaETag(cur) {
		writeError(w, &service.Error{Code: service.CodeConflict, Detail: "the area changed; read it again"})
		return
	}
	f, err := fields(r)
	if err == nil {
		err = only(f, "name")
	}
	var name string
	if err == nil {
		err = requiredString(f, "name", &name)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	a, err := s.opts.Service.RenameArea(r.Context(), id, name)
	if err != nil {
		writeError(w, err)
		return
	}
	writeArea(w, http.StatusOK, a)
}

func (s *Server) deleteArea(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteArea(r.Context(), r.PathValue("area_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) setAreaOrder(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AreaIDs []string `json:"area_ids"`
	}
	if err := decode(r, &body); err != nil || body.AreaIDs == nil {
		writeError(w, bodyError("/area_ids", "the body must be {area_ids: [...]}"))
		return
	}
	if err := s.opts.Service.SetAreaOrder(r.Context(), body.AreaIDs); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) updateDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("device_id")
	f, err := fields(r)
	if err == nil {
		err = only(f, "name", "area_id")
	}
	var p registry.DevicePatch
	if err == nil {
		p.Name, err = optString(f, "name", false)
	}
	if err == nil {
		p.AreaID, err = optString(f, "area_id", true)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	d, err := s.opts.Service.UpdateDevice(r.Context(), id, p)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, deviceJSON(d))
}

func (s *Server) removeDevice(w http.ResponseWriter, r *http.Request) {
	force, err := boolQuery(r, "force")
	if err == nil {
		err = s.opts.Service.RemoveDevice(r.Context(), r.PathValue("device_id"), force != nil && *force)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) updateEntity(w http.ResponseWriter, r *http.Request) {
	f, err := fields(r)
	if err == nil {
		err = only(f, "name", "area_id", "icon", "hidden", "favorite")
	}
	var p registry.EntityPatch
	steps := []func() error{
		func() (e error) { p.Name, e = optString(f, "name", false); return },
		func() (e error) { p.AreaID, e = optString(f, "area_id", true); return },
		func() (e error) { p.Icon, e = optString(f, "icon", true); return },
		func() (e error) { p.Hidden, e = optBool(f, "hidden"); return },
		func() (e error) { p.Favorite, e = optBool(f, "favorite"); return },
	}
	for _, step := range steps {
		if err == nil {
			err = step()
		}
	}
	if err != nil {
		writeError(w, err)
		return
	}
	e, err := s.opts.Service.UpdateEntity(r.Context(), r.PathValue("entity_id"), p)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, entityJSON(e))
}

// fields reads a JSON object body as raw fields, so a PATCH can tell an
// absent field from null.
func fields(r *http.Request) (map[string]json.RawMessage, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	var f map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(b, &f)
	}
	if err != nil || f == nil {
		return nil, bodyError("", "the body must be a JSON object")
	}
	return f, nil
}

// only refuses fields outside names (additionalProperties: false).
func only(f map[string]json.RawMessage, names ...string) error {
	allowed := map[string]bool{}
	for _, n := range names {
		allowed[n] = true
	}
	for k := range f {
		if !allowed[k] {
			return bodyError("/"+k, "unknown field "+k)
		}
	}
	return nil
}

func requiredString(f map[string]json.RawMessage, name string, dst *string) error {
	v, err := optString(f, name, false)
	if err != nil {
		return err
	}
	if v == nil {
		return bodyError("/"+name, name+" is required")
	}
	*dst = *v
	return nil
}

// optString reads an optional string field. With nullable, null is
// returned as "" (unassigned, no icon); otherwise null is refused.
func optString(f map[string]json.RawMessage, name string, nullable bool) (*string, error) {
	raw, ok := f[name]
	if !ok {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		if !nullable {
			return nil, bodyError("/"+name, name+" can't be null")
		}
		empty := ""
		return &empty, nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil, bodyError("/"+name, name+" must be a string")
	}
	if name == "area_id" && !areaIDRe.MatchString(s) {
		return nil, bodyError("/area_id", "area_id is not an area ID")
	}
	return &s, nil
}

func optBool(f map[string]json.RawMessage, name string) (*bool, error) {
	raw, ok := f[name]
	if !ok {
		return nil, nil
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return nil, bodyError("/"+name, name+" must be true or false")
	}
	return &b, nil
}

func bodyError(path, msg string) error {
	return &service.Error{Code: service.CodeValidation, Detail: msg,
		Fields: []service.FieldError{{Path: path, Code: "invalid", Message: msg}}}
}

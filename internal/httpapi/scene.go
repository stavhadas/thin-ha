package httpapi

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/stavhadas/thin-ha/internal/rules"
	"github.com/stavhadas/thin-ha/internal/service"
)

// Scenes, helpers and the notification inbox (api/openapi.yaml).
func (s *Server) addScenes() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/scenes", RoleUser, s.listScenes},
		{http.MethodPost, "/scenes", RoleAdmin, s.createScene},
		{http.MethodPost, "/scenes/capture", RoleAdmin, s.captureScene},
		{http.MethodGet, "/scenes/{scene_id}", RoleUser, s.getScene},
		{http.MethodPut, "/scenes/{scene_id}", RoleAdmin, s.replaceScene},
		{http.MethodDelete, "/scenes/{scene_id}", RoleAdmin, s.deleteScene},
		{http.MethodPost, "/scenes/{scene_id}/apply", RoleUser, s.applyScene},
		{http.MethodGet, "/helpers", RoleUser, s.listHelpers},
		{http.MethodPost, "/helpers", RoleAdmin, s.createHelper},
		{http.MethodPatch, "/helpers/{entity_id}", RoleAdmin, s.updateHelper},
		{http.MethodDelete, "/helpers/{entity_id}", RoleAdmin, s.deleteHelper},
		{http.MethodGet, "/notifications", RoleUser, s.listNotifications},
		{http.MethodPost, "/notifications/read_all", RoleUser, s.readAllNotifications},
		{http.MethodPatch, "/notifications/{notification_id}", RoleUser, s.updateNotification},
		{http.MethodDelete, "/notifications/{notification_id}", RoleUser, s.deleteNotification},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

// rawDoc reads a JSON document body; the service checks its content.
func rawDoc(r *http.Request, what string) (json.RawMessage, error) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(b) > maxBody || !json.Valid(b) {
		return nil, bodyError("", "the body must be "+what)
	}
	return b, nil
}

// docETag is a saved document's version (contracts.md §2.7).
func docETag(raw json.RawMessage, updated time.Time, extra ...any) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s\x00%d\x00%v", raw, updated.UnixNano(), extra)
	return fmt.Sprintf(`"%016x"`, h.Sum64())
}

func problemsJSON(ps []rules.Problem) []map[string]any {
	out := []map[string]any{}
	for _, p := range ps {
		out = append(out, map[string]any{"code": p.Code, "path": p.Path, "message": p.Message})
	}
	return out
}

func sceneJSON(sc service.Scene) map[string]any {
	out := map[string]any{"id": sc.ID, "document": sc.Raw, "created_at": ts(sc.Created), "updated_at": ts(sc.Updated)}
	if len(sc.Problems) > 0 {
		out["problems"] = problemsJSON(sc.Problems)
	}
	return out
}

func writeScene(w http.ResponseWriter, status int, sc service.Scene) {
	w.Header().Set("ETag", docETag(sc.Raw, sc.Updated))
	writeJSON(w, status, sceneJSON(sc))
}

func notFound(what string) error {
	return &service.Error{Code: service.CodeNotFound, Detail: "no such " + what}
}

func (s *Server) listScenes(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]any{}
	for _, sc := range s.opts.Service.Scenes() {
		out = append(out, sceneJSON(sc))
	}
	writeJSON(w, http.StatusOK, map[string]any{"scenes": out})
}

func (s *Server) getScene(w http.ResponseWriter, r *http.Request) {
	sc, ok := s.opts.Service.Scene(r.PathValue("scene_id"))
	if !ok {
		writeError(w, notFound("scene"))
		return
	}
	writeScene(w, http.StatusOK, sc)
}

func (s *Server) createScene(w http.ResponseWriter, r *http.Request) {
	raw, err := rawDoc(r, "a scene document (schemas/scene.v1.json)")
	var sc service.Scene
	if err == nil {
		sc, err = s.opts.Service.CreateScene(r.Context(), raw)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeScene(w, http.StatusCreated, sc)
}

func (s *Server) replaceScene(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("scene_id")
	cur, ok := s.opts.Service.Scene(id)
	if !ok {
		writeError(w, notFound("scene"))
		return
	}
	if m := r.Header.Get("If-Match"); m != "" && m != docETag(cur.Raw, cur.Updated) {
		writeError(w, &service.Error{Code: service.CodeConflict, Detail: "the scene changed; read it again"})
		return
	}
	raw, err := rawDoc(r, "a scene document (schemas/scene.v1.json)")
	var sc service.Scene
	if err == nil {
		sc, err = s.opts.Service.ReplaceScene(r.Context(), id, raw)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeScene(w, http.StatusOK, sc)
}

func (s *Server) deleteScene(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteScene(r.Context(), r.PathValue("scene_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) captureScene(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name      string   `json:"name"`
		EntityIDs []string `json:"entity_ids"`
	}
	if err := decode(r, &body); err != nil || len(body.EntityIDs) == 0 || len(body.EntityIDs) > 100 {
		writeError(w, bodyError("/entity_ids", "the body must be {name, entity_ids} with 1 to 100 entity IDs"))
		return
	}
	for i, id := range body.EntityIDs {
		if !entityIDRe.MatchString(id) {
			writeError(w, bodyError(fmt.Sprintf("/entity_ids/%d", i), "not an entity ID"))
			return
		}
	}
	doc, skipped, err := s.opts.Service.CaptureScene(r.Context(), body.Name, body.EntityIDs)
	if err != nil {
		writeError(w, err)
		return
	}
	sk := []map[string]any{}
	for _, x := range skipped {
		sk = append(sk, map[string]any{"entity_id": x.EntityID, "reason": x.Reason})
	}
	writeJSON(w, http.StatusOK, map[string]any{"document": doc, "skipped": sk})
}

func (s *Server) applyScene(w http.ResponseWriter, r *http.Request) {
	failed, err := s.opts.Service.ApplyScene(r.Context(), r.PathValue("scene_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	out := []map[string]any{}
	for _, f := range failed {
		p, _ := Problem(f.Err)
		out = append(out, map[string]any{"entity_id": f.EntityID, "error": p})
	}
	writeJSON(w, http.StatusOK, map[string]any{"failed": out})
}

func helperJSON(h service.Helper) map[string]any {
	return map[string]any{"entity_id": h.EntityID, "document": h.Raw, "created_at": ts(h.Created), "updated_at": ts(h.Updated)}
}

func (s *Server) listHelpers(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]any{}
	for _, h := range s.opts.Service.Helpers() {
		out = append(out, helperJSON(h))
	}
	writeJSON(w, http.StatusOK, map[string]any{"helpers": out})
}

func (s *Server) createHelper(w http.ResponseWriter, r *http.Request) {
	raw, err := rawDoc(r, "a helper document (schemas/helper.v1.json)")
	var h service.Helper
	if err == nil {
		h, err = s.opts.Service.CreateHelper(r.Context(), raw)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, helperJSON(h))
}

func (s *Server) updateHelper(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name            *string `json:"name"`
		Initial         *string `json:"initial"`
		DefaultDuration *string `json:"default_duration"`
		Restore         *bool   `json:"restore"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("", "the body must be a HelperPatch"))
		return
	}
	h, err := s.opts.Service.UpdateHelper(r.Context(), r.PathValue("entity_id"), service.HelperPatch{
		Name: body.Name, Initial: body.Initial, DefaultDuration: body.DefaultDuration, Restore: body.Restore})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, helperJSON(h))
}

func (s *Server) deleteHelper(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteHelper(r.Context(), r.PathValue("entity_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func notificationJSON(n service.Notification) map[string]any {
	out := map[string]any{"id": n.ID, "created_at": ts(n.At), "title": n.Title, "message": n.Message, "read": n.Read}
	if n.Source.Kind != "" {
		src := map[string]any{"kind": n.Source.Kind}
		if n.Source.ID != "" {
			src["id"] = n.Source.ID
		}
		out["source"] = src
	}
	return out
}

var notificationIDRe = regexp.MustCompile(`^ntf_[0-9A-HJKMNP-TV-Z]{26}$`)

func (s *Server) listNotifications(w http.ResponseWriter, r *http.Request) {
	unread, err := boolQuery(r, "unread")
	var limit int
	var cursor string
	if err == nil {
		limit, cursor, err = pageQuery(r)
	}
	if err == nil && cursor != "" && !notificationIDRe.MatchString(cursor) {
		err = invalidParam("cursor")
	}
	var page service.NotificationPage
	if err == nil {
		page, err = s.opts.Service.Notifications(r.Context(), unread != nil && *unread, limit, cursor)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	items := []map[string]any{}
	for _, n := range page.Items {
		items = append(items, notificationJSON(n))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "unread_count": page.Unread, "next_cursor": nextCursor(page.NextCursor)})
}

func (s *Server) readAllNotifications(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.MarkAllNotificationsRead(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) updateNotification(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Read *bool `json:"read"`
	}
	if err := decode(r, &body); err != nil || body.Read == nil {
		writeError(w, bodyError("/read", "the body must be {read}"))
		return
	}
	n, err := s.opts.Service.SetNotificationRead(r.Context(), r.PathValue("notification_id"), *body.Read)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, notificationJSON(n))
}

func (s *Server) deleteNotification(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteNotification(r.Context(), r.PathValue("notification_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

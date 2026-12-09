package httpapi

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/service"
)

var timestampRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{1,3})?Z$`)

func (s *Server) addHistory() {
	s.add(Route{Method: http.MethodGet, Path: API + "/history", Role: RoleUser, API: true, Handler: http.HandlerFunc(s.getHistory)})
	s.add(Route{Method: http.MethodGet, Path: API + "/logbook", Role: RoleUser, API: true, Handler: http.HandlerFunc(s.getLogbook)})
}

// timeQuery parses an optional timestamp parameter (common.json timestamp).
func timeQuery(r *http.Request, name string) (time.Time, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, v)
	if err != nil || !timestampRe.MatchString(v) {
		return time.Time{}, invalidParam(name)
	}
	return t, nil
}

// pageQuery parses limit (1–1000, default 100) and cursor (contracts.md §2.6).
func pageQuery(r *http.Request) (limit int, cursor string, err error) {
	limit = 100
	if v := r.URL.Query().Get("limit"); v != "" {
		if limit, err = strconv.Atoi(v); err != nil || limit < 1 || limit > 1000 {
			return 0, "", invalidParam("limit")
		}
	}
	cursor = r.URL.Query().Get("cursor")
	if len(cursor) > 200 {
		return 0, "", invalidParam("cursor")
	}
	return limit, cursor, nil
}

func nextCursor(c string) any {
	if c == "" {
		return nil
	}
	return c
}

func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) {
	var q service.HistoryQuery
	err := func() (err error) {
		v := r.URL.Query().Get("entity_ids")
		if v == "" {
			return invalidParam("entity_ids")
		}
		q.EntityIDs = strings.Split(v, ",")
		if len(q.EntityIDs) > 20 {
			return invalidParam("entity_ids")
		}
		for _, id := range q.EntityIDs {
			if !entityIDRe.MatchString(id) {
				return invalidParam("entity_ids")
			}
		}
		if r.URL.Query().Get("from") == "" {
			return invalidParam("from")
		}
		if q.From, err = timeQuery(r, "from"); err != nil {
			return err
		}
		if q.To, err = timeQuery(r, "to"); err != nil {
			return err
		}
		q.Limit, q.Cursor, err = pageQuery(r)
		return err
	}()
	if err != nil {
		writeError(w, err)
		return
	}
	series, next, err := s.opts.Service.History(r.Context(), q)
	if err != nil {
		writeError(w, err)
		return
	}
	out := []map[string]any{}
	for _, sr := range series {
		points := []map[string]any{}
		for _, p := range sr.Points {
			pt := map[string]any{"t": ts(p.At), "state": p.State}
			if len(p.Attributes) > 0 {
				pt["attributes"] = p.Attributes
			}
			points = append(points, pt)
		}
		out = append(out, map[string]any{"entity_id": sr.EntityID, "points": points})
	}
	writeJSON(w, http.StatusOK, map[string]any{"entities": out, "next_cursor": nextCursor(next)})
}

func (s *Server) getLogbook(w http.ResponseWriter, r *http.Request) {
	var q service.LogbookQuery
	err := func() (err error) {
		if q.From, err = timeQuery(r, "from"); err != nil {
			return err
		}
		if q.To, err = timeQuery(r, "to"); err != nil {
			return err
		}
		if q.AreaID, err = query(r, "area_id", areaIDRe); err != nil {
			return err
		}
		if q.DeviceID, err = query(r, "device_id", deviceIDRe); err != nil {
			return err
		}
		if q.EntityID, err = query(r, "entity_id", entityIDRe); err != nil {
			return err
		}
		q.Limit, q.Cursor, err = pageQuery(r)
		return err
	}()
	if err != nil {
		writeError(w, err)
		return
	}
	entries, next, err := s.opts.Service.Logbook(r.Context(), q)
	if err != nil {
		writeError(w, err)
		return
	}
	items := []map[string]any{}
	for _, e := range entries {
		item := map[string]any{"t": ts(e.At), "kind": e.Kind, "message": e.Message, "data": e.Data}
		if e.EntityID != "" {
			item["entity_id"] = e.EntityID
		}
		if e.DeviceID != "" {
			item["device_id"] = e.DeviceID
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "next_cursor": nextCursor(next)})
}

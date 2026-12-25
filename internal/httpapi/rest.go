package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
)

// API is the prefix of the REST API.
const API = "/api/v1"

// maxBody bounds request bodies.
const maxBody = 64 << 10

func (s *Server) addREST() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/areas", RoleUser, s.listAreas},
		{http.MethodGet, "/devices", RoleUser, s.listDevices},
		{http.MethodGet, "/devices/{device_id}", RoleUser, s.getDevice},
		{http.MethodGet, "/entities", RoleUser, s.listEntities},
		{http.MethodGet, "/entities/{entity_id}", RoleUser, s.getEntity},
		{http.MethodPost, "/entities/{entity_id}/command", RoleUser, s.commandEntity},
		{http.MethodGet, "/states", RoleUser, s.listStates},
		{http.MethodGet, "/adapters", RoleUser, s.listAdapters},
		{http.MethodPut, "/adapters/{adapter}/credential", RoleAdmin, s.setCredential},
		{http.MethodDelete, "/adapters/{adapter}/credential", RoleAdmin, s.removeCredential},
		{http.MethodGet, "/zigbee", RoleUser, s.getZigbee},
		{http.MethodPost, "/zigbee/permit_join", RoleAdmin, s.startPermitJoin},
		{http.MethodDelete, "/zigbee/permit_join", RoleAdmin, s.stopPermitJoin},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

// Timestamps are RFC 3339, UTC, millisecond precision (contracts.md §2.3).
func ts(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func entityJSON(e service.Entity) map[string]any {
	attrs := e.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	return map[string]any{
		"id": e.ID, "domain": e.Domain, "device_id": nullable(e.DeviceID), "name": e.Name,
		"area_id": nullable(e.AreaID), "icon": nullable(e.Icon), "hidden": e.Hidden, "favorite": e.Favorite,
		"device_class": nullable(e.DeviceClass), "state": e.State, "attributes": attrs, "available": e.Available,
		"last_changed": ts(e.LastChanged), "last_updated": ts(e.LastUpdated),
	}
}

func stateJSON(st state.State) map[string]any {
	attrs := st.Attributes
	if attrs == nil {
		attrs = map[string]any{}
	}
	return map[string]any{
		"entity_id": st.EntityID, "state": st.State, "attributes": attrs, "available": st.Available,
		"last_changed": ts(st.LastChanged), "last_updated": ts(st.LastUpdated),
	}
}

func deviceJSON(d service.Device) map[string]any {
	ids := d.EntityIDs
	if ids == nil {
		ids = []string{}
	}
	return map[string]any{
		"id": d.ID, "adapter": d.Adapter, "name": d.Name, "area_id": nullable(d.AreaID),
		"manufacturer": nullable(d.Manufacturer), "model": nullable(d.Model), "firmware": nullable(d.Firmware),
		"power_source": d.PowerSource, "status": d.Status, "available": d.Available,
		"last_seen_at": nil, "link_quality": nil, "entity_ids": ids,
	}
}

func permitJSON(st adapter.Status) map[string]any {
	if !st.PermitJoin || st.PermitJoinUntil.IsZero() {
		return map[string]any{"open": st.PermitJoin, "until": nil}
	}
	return map[string]any{"open": true, "until": ts(st.PermitJoinUntil)}
}

func zigbeeJSON(st adapter.Status) map[string]any {
	out := map[string]any{"adapter_status": st.State, "reason": nullable(st.Reason), "permit_join": permitJSON(st),
		"coordinator": nil, "network": nil}
	if c := st.Coordinator; c.Family != "" || c.Port != "" {
		coord := map[string]any{"port": c.Port, "firmware": c.Firmware}
		if c.Family != "" {
			coord["family"] = c.Family
		}
		out["coordinator"] = coord
	}
	if st.Network.Channel != 0 {
		out["network"] = map[string]any{"channel": st.Network.Channel, "pan_id": st.Network.PanID}
	}
	return out
}

// EventJSON is the wire form of a bus event (ws-protocol.md §4).
func EventJSON(ev state.Event) map[string]any {
	out := map[string]any{"type": ev.Type}
	switch d := ev.Data.(type) {
	case state.State:
		for k, v := range stateJSON(d) {
			out[k] = v
		}
	case service.Entity:
		out["entity"] = entityJSON(d)
	case service.Device:
		out["device"] = deviceJSON(d)
	case service.Link:
		out["link"] = linkJSON(d)
	case service.Notification:
		out["notification"] = notificationJSON(d)
	case service.RemoteStatus:
		out["remote"] = remoteJSON(d)
	case map[string]any:
		for k, v := range d {
			if t, ok := v.(time.Time); ok {
				v = ts(t)
			}
			out[k] = v
		}
	}
	return out
}

func (s *Server) listAreas(w http.ResponseWriter, _ *http.Request) {
	areas := []map[string]any{}
	for _, a := range s.opts.Service.Areas() {
		areas = append(areas, map[string]any{"id": a.ID, "name": a.Name, "order": a.Order})
	}
	writeJSON(w, http.StatusOK, map[string]any{"areas": areas})
}

var (
	areaIDRe   = regexp.MustCompile(`^area_[0-9A-HJKMNP-TV-Z]{26}$`)
	deviceIDRe = regexp.MustCompile(`^0x[0-9a-f]{16}$`)
	entityIDRe = regexp.MustCompile(`^[a-z][a-z_]{0,30}\.[a-z0-9_]{1,100}$`)
	domainRe   = regexp.MustCompile(`^[a-z][a-z_]{0,30}$`)
)

// query reads an optional query parameter and checks it against re.
func query(r *http.Request, name string, re *regexp.Regexp) (string, error) {
	v := r.URL.Query().Get(name)
	if v != "" && re != nil && !re.MatchString(v) {
		return "", invalidParam(name)
	}
	return v, nil
}

func boolQuery(r *http.Request, name string) (*bool, error) {
	switch r.URL.Query().Get(name) {
	case "":
		return nil, nil
	case "true":
		t := true
		return &t, nil
	case "false":
		f := false
		return &f, nil
	}
	return nil, invalidParam(name)
}

func invalidParam(name string) error {
	return &service.Error{Code: service.CodeValidation, Detail: "invalid query parameter " + name,
		Fields: []service.FieldError{{Path: "/" + name, Code: "pattern", Message: "invalid value"}}}
}

var deviceStatuses = map[string]bool{"": true, "interviewing": true, "ready": true, "unsupported": true, "removed": true}

func (s *Server) listDevices(w http.ResponseWriter, r *http.Request) {
	area, err := query(r, "area_id", areaIDRe)
	status := r.URL.Query().Get("status")
	if err == nil && !deviceStatuses[status] {
		err = invalidParam("status")
	}
	if err != nil {
		writeError(w, err)
		return
	}
	devices := []map[string]any{}
	for _, d := range s.opts.Service.Devices(status, area) {
		devices = append(devices, deviceJSON(d))
	}
	writeJSON(w, http.StatusOK, map[string]any{"devices": devices})
}

func (s *Server) getDevice(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("device_id")
	d, ok := s.opts.Service.Device(id)
	if !deviceIDRe.MatchString(id) || !ok {
		writeError(w, &service.Error{Code: service.CodeNotFound, Detail: "no such device"})
		return
	}
	out := deviceJSON(d)
	entities := []map[string]any{}
	for _, e := range s.opts.Service.Entities(service.EntityFilter{DeviceID: id, IncludeHidden: true}) {
		entities = append(entities, entityJSON(e))
	}
	out["entities"] = entities
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listEntities(w http.ResponseWriter, r *http.Request) {
	var f service.EntityFilter
	var err error
	errs := []error{}
	f.AreaID, err = query(r, "area_id", areaIDRe)
	errs = append(errs, err)
	f.Domain, err = query(r, "domain", domainRe)
	errs = append(errs, err)
	f.DeviceID, err = query(r, "device_id", deviceIDRe)
	errs = append(errs, err)
	f.Favorite, err = boolQuery(r, "favorite")
	errs = append(errs, err)
	hidden, err := boolQuery(r, "include_hidden")
	errs = append(errs, err)
	if err := errors.Join(errs...); err != nil {
		writeError(w, firstErr(errs))
		return
	}
	f.IncludeHidden = hidden != nil && *hidden
	entities := []map[string]any{}
	for _, e := range s.opts.Service.Entities(f) {
		entities = append(entities, entityJSON(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"entities": entities})
}

func firstErr(errs []error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Server) getEntity(w http.ResponseWriter, r *http.Request) {
	e, ok := s.opts.Service.Entity(r.PathValue("entity_id"))
	if !ok {
		writeError(w, &service.Error{Code: service.CodeEntityNotFound, Detail: "no such entity"})
		return
	}
	writeJSON(w, http.StatusOK, entityJSON(e))
}

func (s *Server) commandEntity(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Command string         `json:"command"`
		Params  map[string]any `json:"params"`
	}
	if err := decode(r, &body); err != nil || body.Command == "" {
		writeError(w, &service.Error{Code: service.CodeValidation, Detail: "the body must be {command, params?}",
			Fields: []service.FieldError{{Path: "/command", Code: "required", Message: "command is required"}}})
		return
	}
	params, _ := number(body.Params).(map[string]any)
	acc, err := s.opts.Service.Command(r.Context(), r.PathValue("entity_id"), body.Command, params)
	if err != nil {
		writeError(w, err)
		return
	}
	out := map[string]any{"accepted_at": ts(acc.At)}
	if len(acc.Notes) > 0 {
		out["notes"] = acc.Notes
	}
	writeJSON(w, http.StatusAccepted, out)
}

// decode reads a JSON body with unknown fields refused.
func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, maxBody))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	return dec.Decode(v)
}

// number turns json.Number values, also inside arrays and maps, into
// float64, the form the service expects.
func number(v any) any {
	switch x := v.(type) {
	case json.Number:
		f, _ := x.Float64() // a json.Number always parses
		return f
	case []any:
		for i := range x {
			x[i] = number(x[i])
		}
	case map[string]any:
		for k := range x {
			x[k] = number(x[k])
		}
	}
	return v
}

func (s *Server) listStates(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if v := r.URL.Query().Get("entity_ids"); v != "" {
		ids = strings.Split(v, ",")
		if len(ids) > 200 {
			writeError(w, invalidParam("entity_ids"))
			return
		}
		for _, id := range ids {
			if !entityIDRe.MatchString(id) {
				writeError(w, invalidParam("entity_ids"))
				return
			}
		}
	}
	states := []map[string]any{}
	for _, st := range s.opts.Service.States(ids) {
		states = append(states, stateJSON(st))
	}
	writeJSON(w, http.StatusOK, map[string]any{"states": states})
}

func (s *Server) getZigbee(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, zigbeeJSON(s.opts.Service.Zigbee()))
}

func (s *Server) listAdapters(w http.ResponseWriter, _ *http.Request) {
	list := []map[string]any{}
	for _, a := range s.opts.Service.Adapters() {
		v := map[string]any{"name": a.Name, "adapter_status": a.State, "reason": nullable(a.Reason),
			"permit_join": permitJSON(a.Status)}
		if a.Credential != nil {
			v["credential"] = map[string]any{"set": *a.Credential}
		}
		list = append(list, v)
	}
	writeJSON(w, http.StatusOK, map[string]any{"adapters": list})
}

// setCredential stores an adapter's credential (decision 0014). The
// secret is never echoed or logged.
func (s *Server) setCredential(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Secret string `json:"secret"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("/secret", "the body must be {secret}"))
		return
	}
	if err := s.opts.Service.SetAdapterCredential(r.Context(), r.PathValue("adapter"), body.Secret); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) removeCredential(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.RemoveAdapterCredential(r.Context(), r.PathValue("adapter")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) startPermitJoin(w http.ResponseWriter, r *http.Request) {
	body := struct {
		Seconds *int `json:"seconds"`
	}{}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, &service.Error{Code: service.CodeValidation, Detail: "the body must be {seconds?}",
				Fields: []service.FieldError{{Path: "/seconds", Code: "type", Message: "seconds must be an integer"}}})
			return
		}
	}
	secs := 120
	if body.Seconds != nil {
		secs = *body.Seconds
	}
	until, err := s.opts.Service.PermitJoin(r.Context(), secs)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"open": true, "until": ts(until)})
}

func (s *Server) stopPermitJoin(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.StopPermitJoin(r.Context()); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"open": false, "until": nil})
}

// Problems (contracts.md §2.5).
var problems = map[string]struct {
	status int
	title  string
}{
	service.CodeValidation:          {http.StatusBadRequest, "Validation failed"},
	service.CodeUnauthenticated:     {http.StatusUnauthorized, "Not logged in"},
	service.CodeForbidden:           {http.StatusForbidden, "Forbidden"},
	service.CodeOnboardingCompleted: {http.StatusForbidden, "Onboarding is done"},
	service.CodeLastAdmin:           {http.StatusConflict, "Last admin"},
	service.CodeUsernameTaken:       {http.StatusConflict, "Username taken"},
	service.CodeNotFound:            {http.StatusNotFound, "Not found"},
	service.CodeEntityNotFound:      {http.StatusNotFound, "Entity not found"},
	service.CodeEntityUnavailable:   {http.StatusConflict, "Entity unavailable"},
	service.CodeNotSupported:        {http.StatusConflict, "Not supported"},
	service.CodeRateLimited:         {http.StatusTooManyRequests, "Too many requests"},
	service.CodeAdapterUnavailable:  {http.StatusServiceUnavailable, "Adapter unavailable"},
	service.CodeConflict:            {http.StatusPreconditionFailed, "Changed since it was read"},
	service.CodeDeviceNotResponding: {http.StatusConflict, "Device not responding"},
	service.CodeSlugTaken:           {http.StatusConflict, "Slug taken"},
	service.CodeAlreadyRunning:      {http.StatusConflict, "Already running"},
	service.CodeInternal:            {http.StatusInternalServerError, "Internal error"},
}

// Problem returns the RFC 9457 body and HTTP status for err.
func Problem(err error) (map[string]any, int) {
	code := service.CodeOf(err)
	p, ok := problems[code]
	if !ok {
		code, p = service.CodeInternal, problems[service.CodeInternal]
	}
	out := map[string]any{"type": "https://thin-ha.invalid/problems/" + code, "title": p.title, "status": p.status, "code": code}
	var se *service.Error
	if errors.As(err, &se) && code != service.CodeInternal {
		out["detail"] = se.Detail
		if len(se.Fields) > 0 {
			fields := make([]map[string]string, 0, len(se.Fields))
			for _, f := range se.Fields {
				fields = append(fields, map[string]string{"path": f.Path, "code": f.Code, "message": f.Message})
			}
			out["errors"] = fields
		}
	}
	return out, p.status
}

func writeError(w http.ResponseWriter, err error) {
	body, status := Problem(err)
	if status == http.StatusTooManyRequests {
		wait := time.Second
		var se *service.Error
		if errors.As(err, &se) && se.RetryAfter > 0 {
			wait = se.RetryAfter
		}
		w.Header().Set("Retry-After", strconv.Itoa(int((wait+time.Second-1)/time.Second)))
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

package httpapi

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/stavhadas/thin-ha/internal/service"
)

func (s *Server) addAutomations() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/automations", RoleUser, s.listAutomations},
		{http.MethodPost, "/automations", RoleAdmin, s.createAutomation},
		{http.MethodPost, "/automations/validate", RoleAdmin, s.validateAutomation},
		{http.MethodGet, "/automations/{automation_id}", RoleUser, s.getAutomation},
		{http.MethodPut, "/automations/{automation_id}", RoleAdmin, s.replaceAutomation},
		{http.MethodPatch, "/automations/{automation_id}", RoleAdmin, s.setAutomationEnabled},
		{http.MethodDelete, "/automations/{automation_id}", RoleAdmin, s.deleteAutomation},
		{http.MethodPost, "/automations/{automation_id}/run", RoleUser, s.runAutomation},
		{http.MethodGet, "/automations/{automation_id}/trace", RoleUser, s.getAutomationTrace},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

// automationJSON is an AutomationRecord.
func automationJSON(a service.Automation) map[string]any {
	out := map[string]any{"id": a.ID, "document": a.Raw, "problems": problemsJSON(a.Problems), "running": a.Running,
		"last_run_at": nil, "last_result": nil, "created_at": ts(a.Created), "updated_at": ts(a.Updated)}
	if !a.LastRunAt.IsZero() {
		out["last_run_at"], out["last_result"] = ts(a.LastRunAt), a.LastResult
	}
	return out
}

func automationETag(a service.Automation) string { return docETag(a.Raw, a.Updated) }

func writeAutomation(w http.ResponseWriter, status int, a service.Automation) {
	w.Header().Set("ETag", automationETag(a))
	writeJSON(w, status, automationJSON(a))
}

const automationBody = "an automation document (schemas/automation.v1.json)"

func (s *Server) listAutomations(w http.ResponseWriter, _ *http.Request) {
	out := []map[string]any{}
	for _, a := range s.opts.Service.Automations() {
		out = append(out, automationJSON(a))
	}
	writeJSON(w, http.StatusOK, map[string]any{"automations": out})
}

func (s *Server) getAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.opts.Service.Automation(r.PathValue("automation_id"))
	if !ok {
		writeError(w, notFound("automation"))
		return
	}
	writeAutomation(w, http.StatusOK, a)
}

func (s *Server) createAutomation(w http.ResponseWriter, r *http.Request) {
	raw, err := rawDoc(r, automationBody)
	var a service.Automation
	if err == nil {
		a, err = s.opts.Service.CreateAutomation(r.Context(), raw)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeAutomation(w, http.StatusCreated, a)
}

// validateAutomation always answers 200 with valid and the problems.
func (s *Server) validateAutomation(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil || len(b) > maxBody || !json.Valid(b) {
		writeJSON(w, http.StatusOK, map[string]any{"valid": false, "errors": []map[string]any{
			{"path": "", "code": "type", "message": "the body must be a JSON object"}}})
		return
	}
	problems, err := s.opts.Service.ValidateAutomation(r.Context(), b)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"valid": len(problems) == 0, "errors": problemsJSON(problems)})
}

// ifMatch checks If-Match against the automation's current version.
func (s *Server) ifMatch(w http.ResponseWriter, r *http.Request, id string) bool {
	cur, ok := s.opts.Service.Automation(id)
	if !ok {
		writeError(w, notFound("automation"))
		return false
	}
	if m := r.Header.Get("If-Match"); m != "" && m != automationETag(cur) {
		writeError(w, &service.Error{Code: service.CodeConflict, Detail: "the automation changed; read it again"})
		return false
	}
	return true
}

func (s *Server) replaceAutomation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("automation_id")
	if !s.ifMatch(w, r, id) {
		return
	}
	raw, err := rawDoc(r, automationBody)
	var a service.Automation
	if err == nil {
		a, err = s.opts.Service.ReplaceAutomation(r.Context(), id, raw)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeAutomation(w, http.StatusOK, a)
}

func (s *Server) setAutomationEnabled(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("automation_id")
	if !s.ifMatch(w, r, id) {
		return
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decode(r, &body); err != nil || body.Enabled == nil {
		writeError(w, bodyError("/enabled", "the body must be {enabled}"))
		return
	}
	a, err := s.opts.Service.SetAutomationEnabled(r.Context(), id, *body.Enabled)
	if err != nil {
		writeError(w, err)
		return
	}
	writeAutomation(w, http.StatusOK, a)
}

func (s *Server) deleteAutomation(w http.ResponseWriter, r *http.Request) {
	if err := s.opts.Service.DeleteAutomation(r.Context(), r.PathValue("automation_id")); err != nil {
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runAutomation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		CheckConditions bool `json:"check_conditions"`
	}
	if r.ContentLength != 0 {
		if err := decode(r, &body); err != nil && !errors.Is(err, io.EOF) {
			writeError(w, bodyError("", "the body must be {check_conditions}"))
			return
		}
	}
	runID, err := s.opts.Service.RunAutomation(r.Context(), r.PathValue("automation_id"), body.CheckConditions)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"run_id": runID})
}

// getAutomationTrace returns the last trace. The engine records a step's
// error as {code, detail}; here it becomes a Problem.
func (s *Server) getAutomationTrace(w http.ResponseWriter, r *http.Request) {
	raw, ok := s.opts.Service.AutomationTrace(r.PathValue("automation_id"))
	if !ok {
		writeError(w, notFound("trace"))
		return
	}
	var trace map[string]any
	if err := json.Unmarshal(raw, &trace); err != nil {
		writeError(w, &service.Error{Code: service.CodeInternal, Detail: "the trace is unreadable", Err: err})
		return
	}
	steps, _ := trace["steps"].([]any)
	for _, st := range steps {
		step, _ := st.(map[string]any)
		e, ok := step["error"].(map[string]any)
		if !ok {
			continue
		}
		code, _ := e["code"].(string)
		detail, _ := e["detail"].(string)
		step["error"], _ = Problem(&service.Error{Code: code, Detail: detail})
	}
	writeJSON(w, http.StatusOK, trace)
}

package httpapi

import (
	"io"
	"net/http"

	"github.com/stavhadas/thin-ha/internal/system"
)

func (s *Server) addSettings() {
	s.add(Route{Method: http.MethodGet, Path: API + "/settings", Role: RoleUser, API: true, Handler: http.HandlerFunc(s.getSettings)})
	s.add(Route{Method: http.MethodPatch, Path: API + "/settings", Role: RoleAdmin, API: true, Handler: http.HandlerFunc(s.updateSettings)})
}

func writeSettings(w http.ResponseWriter, st system.Settings) {
	w.Header().Set("ETag", st.ETag())
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	st, err := s.opts.Service.Settings(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeSettings(w, st)
}

func (s *Server) updateSettings(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody))
	if err != nil {
		writeError(w, bodyError("", "the body must be a JSON object"))
		return
	}
	st, err := s.opts.Service.UpdateSettings(r.Context(), b, r.Header.Get("If-Match"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeSettings(w, st)
}

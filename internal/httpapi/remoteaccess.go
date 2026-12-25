package httpapi

import (
	"net/http"

	"github.com/stavhadas/thin-ha/internal/service"
)

func (s *Server) addRemote() {
	s.add(Route{Method: http.MethodGet, Path: API + "/remote", Role: RoleAdmin, API: true, Handler: http.HandlerFunc(s.getRemote)})
	s.add(Route{Method: http.MethodPatch, Path: API + "/remote", Role: RoleAdmin, API: true, Handler: http.HandlerFunc(s.updateRemote)})
	s.add(Route{Method: http.MethodPost, Path: API + "/remote/logout", Role: RoleAdmin, API: true, Handler: http.HandlerFunc(s.logoutRemote)})
}

func remoteJSON(st service.RemoteStatus) map[string]any {
	out := map[string]any{"available": st.Available, "mode": string(st.Mode), "status": string(st.State), "signed_in": st.SignedIn}
	for name, v := range map[string]string{"reason": st.Reason, "url": st.URL, "login_url": st.LoginURL, "approval_url": st.ApprovalURL} {
		if v != "" {
			out[name] = v
		}
	}
	if !st.ExpiresAt.IsZero() {
		out["sign_in_expires_at"] = ts(st.ExpiresAt)
	}
	return out
}

func writeRemote(w http.ResponseWriter, st service.RemoteStatus, err error) {
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, remoteJSON(st))
}

func (s *Server) getRemote(w http.ResponseWriter, r *http.Request) {
	st, err := s.opts.Service.Remote(r.Context())
	writeRemote(w, st, err)
}

func (s *Server) updateRemote(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Mode string `json:"mode"`
	}
	if err := decode(r, &b); err != nil {
		writeError(w, bodyError("", "the body must be an object with mode"))
		return
	}
	st, err := s.opts.Service.SetRemoteMode(r.Context(), b.Mode)
	writeRemote(w, st, err)
}

func (s *Server) logoutRemote(w http.ResponseWriter, r *http.Request) {
	st, err := s.opts.Service.LogoutRemote(r.Context())
	writeRemote(w, st, err)
}

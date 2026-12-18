package httpapi

import (
	"net/http"

	"github.com/stavhadas/thin-ha/internal/service"
)

func (s *Server) addUsers() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/users", RoleAdmin, s.listUsers},
		{http.MethodPost, "/users", RoleAdmin, s.createUser},
		{http.MethodPatch, "/users/{user_id}", RoleAdmin, s.updateUser},
		{http.MethodDelete, "/users/{user_id}", RoleAdmin, s.deleteUser},
		{http.MethodPost, "/users/{user_id}/password", RoleUser, s.setPassword},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, Handler: r.h})
	}
}

func userJSON(u service.User) map[string]any {
	return map[string]any{"id": u.ID, "username": u.Username, "display_name": u.DisplayName, "role": u.Role, "created_at": ts(u.CreatedAt)}
}

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) {
	list, err := s.opts.Service.Users(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	out := []map[string]any{}
	for _, u := range list {
		out = append(out, userJSON(u))
	}
	writeJSON(w, http.StatusOK, map[string]any{"users": out})
}

// newUser reads a UserCreate body.
func newUser(r *http.Request) (service.NewUser, error) {
	var body struct {
		Username    string       `json:"username"`
		DisplayName string       `json:"display_name"`
		Password    string       `json:"password"`
		Role        service.Role `json:"role"`
	}
	if err := decode(r, &body); err != nil {
		return service.NewUser{}, bodyError("", "the body must be {username, password, display_name?, role?}")
	}
	return service.NewUser{Username: body.Username, DisplayName: body.DisplayName, Password: body.Password, Role: body.Role}, nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) {
	n, err := newUser(r)
	if err != nil {
		writeError(w, err)
		return
	}
	u, err := s.opts.Service.CreateUser(r.Context(), n)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, userJSON(u))
}

func (s *Server) updateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		DisplayName *string       `json:"display_name"`
		Role        *service.Role `json:"role"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("", "the body must be {display_name?, role?}"))
		return
	}
	u, err := s.opts.Service.UpdateUser(r.Context(), r.PathValue("user_id"), body.DisplayName, body.Role)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, userJSON(u))
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request) {
	noContent(w, s.opts.Service.DeleteUser(r.Context(), r.PathValue("user_id")))
}

func (s *Server) setPassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if err := decode(r, &body); err != nil {
		writeError(w, bodyError("/new_password", "the body must be {current_password?, new_password}"))
		return
	}
	noContent(w, s.opts.Service.SetPassword(r.Context(), r.PathValue("user_id"), body.Current, body.New, clientOf(r).IP))
}

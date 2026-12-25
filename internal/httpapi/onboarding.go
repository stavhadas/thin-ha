package httpapi

import (
	"net/http"

	"github.com/stavhadas/thin-ha/internal/system"
)

func (s *Server) addOnboarding() {
	for _, r := range []struct {
		method, path string
		role         Role
		h            http.HandlerFunc
	}{
		{http.MethodGet, "/onboarding", RolePublic, s.getOnboarding},
		{http.MethodPost, "/onboarding/admin", RolePublic, s.onboardingAdmin},
		{http.MethodPost, "/onboarding/location", RoleAdmin, s.onboardingLocation},
		{http.MethodPost, "/onboarding/complete", RoleAdmin, s.onboardingComplete},
	} {
		s.add(Route{Method: r.method, Path: API + r.path, Role: r.role, API: true, LANOnly: true, Handler: r.h})
	}
}

func (s *Server) getOnboarding(w http.ResponseWriter, r *http.Request) {
	o, err := s.opts.Service.Onboarding(r.Context())
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"admin_created": o.AdminCreated, "location_set": o.LocationSet,
		"completed": o.Completed, "coordinator_detected": o.CoordinatorDetected})
}

func (s *Server) onboardingAdmin(w http.ResponseWriter, r *http.Request) {
	n, err := newUser(r)
	if err != nil {
		writeError(w, err)
		return
	}
	secret, u, err := s.opts.Service.CreateFirstAdmin(r.Context(), n, clientOf(r))
	if err != nil {
		writeError(w, err)
		return
	}
	setSession(w, r, secret)
	writeJSON(w, http.StatusCreated, map[string]any{"user": userJSON(u)})
}

func (s *Server) onboardingLocation(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Latitude  *float64 `json:"latitude"`
		Longitude *float64 `json:"longitude"`
		Timezone  string   `json:"timezone"`
		Units     string   `json:"units"`
	}
	if err := decode(r, &body); err != nil || body.Latitude == nil || body.Longitude == nil {
		writeError(w, bodyError("/latitude", "the body must be {latitude, longitude, timezone, units?}"))
		return
	}
	noContent(w, s.opts.Service.SetOnboardingLocation(r.Context(),
		system.Location{Latitude: *body.Latitude, Longitude: *body.Longitude}, body.Timezone, body.Units))
}

func (s *Server) onboardingComplete(w http.ResponseWriter, r *http.Request) {
	noContent(w, s.opts.Service.CompleteOnboarding(r.Context()))
}

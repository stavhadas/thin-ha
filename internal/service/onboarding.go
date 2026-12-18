package service

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/auth"
	"github.com/stavhadas/thin-ha/internal/system"
)

// Onboarding is the progress of the first-run wizard (FR-70).
type Onboarding struct {
	AdminCreated, LocationSet, Completed, CoordinatorDetected bool
}

// Onboarding returns the progress. Everyone may read it: the UI needs it
// to choose between the wizard and the login page.
func (s *Service) Onboarding(ctx context.Context) (Onboarding, error) {
	if s.auth == nil || s.settings == nil {
		return Onboarding{}, errNoAuth
	}
	st, err := s.settings.Onboarding(ctx)
	if err != nil {
		return Onboarding{}, &Error{Code: CodeInternal, Detail: "reading the onboarding state failed", Err: err}
	}
	zb := s.ad.Status()
	return Onboarding{AdminCreated: len(s.auth.Users()) > 0, LocationSet: st.LocationSet, Completed: st.Completed,
		CoordinatorDetected: zb.Coordinator.Port != "" || zb.State == adapter.StatusReady}, nil
}

// onboardingOpen returns the stored progress, or an error once onboarding
// is completed.
func (s *Service) onboardingOpen(ctx context.Context) (system.Onboarding, error) {
	if s.auth == nil || s.settings == nil {
		return system.Onboarding{}, errNoAuth
	}
	st, err := s.settings.Onboarding(ctx)
	if err != nil {
		return st, &Error{Code: CodeInternal, Detail: "reading the onboarding state failed", Err: err}
	}
	if st.Completed {
		return st, errorf(CodeOnboardingCompleted, "onboarding is done")
	}
	return st, nil
}

func (s *Service) saveOnboarding(ctx context.Context, st system.Onboarding) error {
	if err := s.settings.SetOnboarding(ctx, st); err != nil {
		return &Error{Code: CodeInternal, Detail: "saving the onboarding state failed", Err: err}
	}
	return nil
}

// CreateFirstAdmin creates the first admin and logs them in, only while no
// user exists (FR-60). It is the one change that needs no login.
func (s *Service) CreateFirstAdmin(ctx context.Context, n NewUser, c Client) (string, User, error) {
	if _, err := s.onboardingOpen(ctx); err != nil {
		return "", User{}, err
	}
	n.Role = RoleAdmin
	if err := checkNewUser(&n); err != nil {
		return "", User{}, err
	}
	secret, u, err := s.auth.CreateFirstAdmin(ctx, n, c)
	if errors.Is(err, auth.ErrUsersExist) {
		return "", User{}, errorf(CodeForbidden, "the first admin already exists; log in")
	}
	if err == nil {
		s.log.Info("first admin created", "user", u.ID, "ip", c.IP)
	}
	return secret, u, wrapAuth(err, "user")
}

// SetOnboardingLocation saves the location, timezone and units.
func (s *Service) SetOnboardingLocation(ctx context.Context, loc system.Location, timezone, units string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	st, err := s.onboardingOpen(ctx)
	if err != nil {
		return err
	}
	if units == "" {
		units = "metric"
	}
	patch, _ := json.Marshal(map[string]any{"location": loc, "timezone": timezone, "units": units}) // always marshals
	if _, err := s.UpdateSettings(ctx, patch, ""); err != nil {
		return err
	}
	st.LocationSet = true
	return s.saveOnboarding(ctx, st)
}

// CompleteOnboarding ends onboarding. The location may be left for later.
func (s *Service) CompleteOnboarding(ctx context.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	st, err := s.onboardingOpen(ctx)
	if err != nil {
		return err
	}
	st.Completed = true
	return s.saveOnboarding(ctx, st)
}

package service

import (
	"context"
	"encoding/json"
	"time"

	"github.com/stavhadas/thin-ha/internal/remote"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
)

// RemoteStatus is how remote access is doing (FR-73).
type RemoteStatus = remote.Status

// EventRemote is published when the status of remote access changes; its
// Data is the RemoteStatus (ws-protocol §4).
const EventRemote = "remote"

// remoteKey is the settings key of remoteState. It isn't part of the
// settings document: the mode changes only here (decision 0017).
const remoteKey = "remote.state"

// expiryNotice is how long before the Tailscale sign-in ends the hub says so.
const expiryNotice = 14 * 24 * time.Hour

// remoteState is what the hub remembers about remote access.
type remoteState struct {
	Mode remote.Mode `json:"mode"`
	// Worked says that it has been online since the last sign-in, so that
	// needing a new sign-in is news and not a step of the setup.
	Worked bool `json:"worked,omitempty"`
	// ExpiryNoticed is the end of the sign-in that was announced.
	ExpiryNoticed time.Time `json:"expiry_noticed,omitzero"`
}

func loadRemote(ctx context.Context, db *store.DB) (remoteState, error) {
	st := remoteState{Mode: remote.ModeOff}
	raw, ok, err := db.Setting(ctx, remoteKey)
	if err != nil || !ok {
		return st, err
	}
	if json.Unmarshal(raw, &st) != nil || !st.Mode.Valid() {
		st = remoteState{Mode: remote.ModeOff} // unreadable: stay off
	}
	return st, nil
}

// LoadRemoteMode returns the stored mode of remote access. The wiring reads
// it before remote access starts.
func LoadRemoteMode(ctx context.Context, db *store.DB) (remote.Mode, error) {
	st, err := loadRemote(ctx, db)
	return st.Mode, err
}

// changeRemote changes what is stored; change reports whether it did.
func (s *Service) changeRemote(ctx context.Context, change func(*remoteState) bool) error {
	s.remoteMu.Lock()
	defer s.remoteMu.Unlock()
	st, err := loadRemote(ctx, s.db)
	if err != nil {
		return err
	}
	if !change(&st) {
		return nil
	}
	b, _ := json.Marshal(st) // always marshals
	return s.db.PutSetting(ctx, remoteKey, b)
}

func (s *Service) remoteAdmin(ctx context.Context) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	if s.remote == nil || s.db == nil || s.settings == nil {
		return errorf(CodeNotSupported, "this hub has no remote access")
	}
	return nil
}

// Remote returns how remote access is doing.
func (s *Service) Remote(ctx context.Context) (RemoteStatus, error) {
	if err := s.remoteAdmin(ctx); err != nil {
		return RemoteStatus{}, err
	}
	return s.remote.Status(), nil
}

// SetRemoteMode turns remote access on or off, or changes who can reach the
// hub. It can't be turned on before onboarding is done: until then, whoever
// comes first becomes the admin.
func (s *Service) SetRemoteMode(ctx context.Context, name string) (RemoteStatus, error) {
	if err := s.remoteAdmin(ctx); err != nil {
		return RemoteStatus{}, err
	}
	mode := remote.Mode(name)
	if !mode.Valid() {
		return RemoteStatus{}, invalid("/mode", "enum", "the mode must be off, public or tailnet")
	}
	if mode != remote.ModeOff {
		ob, err := s.Onboarding(ctx)
		if err != nil {
			return RemoteStatus{}, err
		}
		if !ob.Completed {
			return RemoteStatus{}, errorf(CodeNotSupported, "finish setting up the hub first")
		}
		if !s.remote.Status().Available {
			return RemoteStatus{}, errorf(CodeNotSupported, "Tailscale is not installed on this hub")
		}
	}
	if err := s.changeRemote(ctx, func(st *remoteState) bool { st.Mode = mode; return true }); err != nil {
		return RemoteStatus{}, &Error{Code: CodeInternal, Detail: "saving the mode failed", Err: err}
	}
	s.log.Info("remote access mode set", "mode", name, "user", PrincipalOf(ctx).UserID)
	return s.remote.SetMode(mode), nil
}

// LogoutRemote turns remote access off and signs the hub out of Tailscale.
func (s *Service) LogoutRemote(ctx context.Context) (RemoteStatus, error) {
	if err := s.remoteAdmin(ctx); err != nil {
		return RemoteStatus{}, err
	}
	if err := s.changeRemote(ctx, func(st *remoteState) bool { *st = remoteState{Mode: remote.ModeOff}; return true }); err != nil {
		return RemoteStatus{}, &Error{Code: CodeInternal, Detail: "saving the mode failed", Err: err}
	}
	s.log.Info("remote access signed out", "user", PrincipalOf(ctx).UserID)
	return s.remote.Logout(), nil
}

// RemoteChanged tells clients about a new status, and the household when
// remote access needs a new sign-in now or soon.
func (s *Service) RemoteChanged(ctx context.Context, st RemoteStatus) {
	s.states.Publish(state.Event{Type: EventRemote, Data: st})
	if s.db == nil {
		return
	}
	var title, message string
	err := s.changeRemote(ctx, func(r *remoteState) bool {
		switch {
		case r.Mode == remote.ModeOff:
			return false
		case st.State == remote.StateNeedsLogin && r.Worked:
			r.Worked = false
			title = "Remote access needs a new sign-in"
			message = "The hub is no longer signed in to Tailscale, so it can't be reached from outside. Sign in again in Settings › Remote access."
			return true
		case st.State == remote.StateOnline:
			changed := !r.Worked
			r.Worked = true
			if !st.ExpiresAt.IsZero() && st.ExpiresAt.Sub(s.clk.Now()) < expiryNotice && !r.ExpiryNoticed.Equal(st.ExpiresAt) {
				r.ExpiryNoticed = st.ExpiresAt
				title = "Remote access ends soon"
				message = "The hub's Tailscale sign-in ends on " + st.ExpiresAt.Format("2 January 2006") + ". To keep remote access, turn off key expiry for the hub in Tailscale's console, or sign in again after that date."
				return true
			}
			return changed
		}
		return false
	})
	if err != nil {
		s.log.Warn("remote access state not saved", "err", err)
	}
	if title != "" {
		if _, err := s.Notify(WithSource(ctx, Source{Kind: "system", ID: "remote"}), title, message); err != nil {
			s.log.Warn("remote access notice not saved", "err", err)
		}
	}
}

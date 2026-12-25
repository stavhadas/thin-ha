package service

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/stavhadas/thin-ha/internal/auth"
)

// User is a person who can log in.
type User = auth.User

// Session is one login.
type Session = auth.Session

// Token is an API token, without its secret.
type Token = auth.Token

// Client is where a login comes from.
type Client = auth.Client

// Password and name limits (api/openapi.yaml UserCreate, TokenCreate).
const (
	minPassword  = 10
	maxPassword  = 256
	maxUserName  = 100
	maxTokenName = 100
)

var usernameRe = regexp.MustCompile(`^[a-z0-9._-]{1,64}$`)

var errNoAuth = &Error{Code: CodeInternal, Detail: "users are not available"}

// wrapAuth turns an error of internal/auth into a contract error.
func wrapAuth(err error, what string) error {
	var locked *auth.LockedError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &locked):
		return &Error{Code: CodeRateLimited, Detail: "too many failed attempts; try again later", RetryAfter: locked.RetryAfter}
	case errors.Is(err, auth.ErrBadCredentials):
		return errorf(CodeUnauthenticated, "wrong username or password")
	case errors.Is(err, auth.ErrNotFound):
		return errorf(CodeNotFound, "no such %s", what)
	case errors.Is(err, auth.ErrLastAdmin):
		return errorf(CodeLastAdmin, "the hub needs at least one admin")
	case errors.Is(err, auth.ErrUsernameTaken):
		return &Error{Code: CodeUsernameTaken, Detail: "this username is already used",
			Fields: []FieldError{{Path: "/username", Code: CodeUsernameTaken, Message: "already used"}}}
	}
	return &Error{Code: CodeInternal, Detail: "saving the " + what + " failed", Err: err}
}

// Login checks a username and password and returns a session cookie value.
func (s *Service) Login(ctx context.Context, username, password string, c Client) (string, User, error) {
	if s.auth == nil {
		return "", User{}, errNoAuth
	}
	if username == "" || password == "" || len(username) > 64 || utf8.RuneCountInString(password) > maxPassword {
		return "", User{}, invalid("", "required", "username and password are required")
	}
	secret, u, err := s.auth.Login(ctx, username, password, c)
	switch {
	case err == nil:
		s.log.Info("user logged in", "user", u.ID, "ip", c.IP, "remote", c.Remote)
		if c.Remote {
			s.notifyRemoteLogin(ctx, u)
		}
	case errors.Is(err, auth.ErrBadCredentials):
		s.log.Warn("login failed", "ip", c.IP, "remote", c.Remote)
	}
	return secret, u, wrapAuth(err, "session")
}

// notifyRemoteLogin tells the household about a new remote login (FR-67). A
// failure is only logged: it must not keep the user out.
func (s *Service) notifyRemoteLogin(ctx context.Context, u User) {
	ctx = WithSource(ctx, Source{Kind: "system", ID: "remote"})
	if _, err := s.Notify(ctx, "New remote login",
		u.DisplayName+" logged in from outside the home. If this wasn't expected, end the login in Settings › Users & access and change the password."); err != nil {
		s.log.Warn("remote login not notified", "err", err)
	}
}

// AuthenticateSession returns who a session cookie belongs to. remote says
// that the request came in on the remote listener.
func (s *Service) AuthenticateSession(secret string, remote bool) (Principal, bool) {
	if s.auth == nil || secret == "" {
		return Principal{}, false
	}
	return s.auth.Session(secret, remote)
}

// AuthenticateToken returns who an API token acts for.
func (s *Service) AuthenticateToken(secret string, remote bool) (Principal, bool) {
	if s.auth == nil {
		return Principal{}, false
	}
	return s.auth.Token(secret, remote)
}

// Touch keeps the session or token of an open connection alive.
func (s *Service) Touch(p Principal) {
	if s.auth != nil {
		s.auth.Touch(p)
	}
}

// Logout ends the caller's session. With a token there is nothing to end.
func (s *Service) Logout(ctx context.Context) error {
	p := PrincipalOf(ctx)
	if s.auth == nil || p.SessionID == "" {
		return nil
	}
	if err := s.auth.RevokeSession(ctx, p.SessionID); !errors.Is(err, auth.ErrNotFound) {
		return wrapAuth(err, "session")
	}
	return nil
}

// Me returns the calling user, with the role they act with.
func (s *Service) Me(ctx context.Context) (User, error) {
	p := PrincipalOf(ctx)
	u, ok := s.user(p.UserID)
	if !ok {
		return User{}, errorf(CodeUnauthenticated, "log in first")
	}
	if p.Remote {
		u.Role = p.Role
	}
	return u, nil
}

func (s *Service) user(id string) (User, bool) {
	if s.auth == nil || id == "" {
		return User{}, false
	}
	return s.auth.User(id)
}

// Sessions returns the active sessions of userID, or of the caller if it
// is empty. Only admins see other users' sessions.
func (s *Service) Sessions(ctx context.Context, userID string) ([]Session, error) {
	p := PrincipalOf(ctx)
	if userID == "" {
		userID = p.UserID
	}
	if userID != p.UserID {
		if err := requireAdmin(ctx); err != nil {
			return nil, err
		}
	}
	if s.auth == nil {
		return nil, errNoAuth
	}
	return s.auth.Sessions(userID), nil
}

// RevokeSession ends a session: one's own, or for admins any.
func (s *Service) RevokeSession(ctx context.Context, id string) error {
	if s.auth == nil {
		return errNoAuth
	}
	owner, ok := s.auth.SessionOwner(id)
	if !ok || owner != PrincipalOf(ctx).UserID {
		// Checked first, so users can't probe for other users' sessions.
		if err := requireAdmin(ctx); err != nil {
			return err
		}
	}
	return wrapAuth(s.auth.RevokeSession(ctx, id), "session")
}

// Users returns every user.
func (s *Service) Users(ctx context.Context) ([]User, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if s.auth == nil {
		return nil, errNoAuth
	}
	return s.auth.Users(), nil
}

// NewUser is a user to create. An empty role is RoleUser.
type NewUser = auth.NewUser

func checkNewUser(n *NewUser) error {
	if n.Role == "" {
		n.Role = RoleUser
	}
	n.DisplayName = strings.TrimSpace(n.DisplayName)
	if !usernameRe.MatchString(n.Username) {
		return invalid("/username", "pattern", "use 1 to 64 of a-z, 0-9, dot, dash and underscore")
	}
	if err := checkDisplayName(n.DisplayName); err != nil {
		return err
	}
	if err := checkRole(n.Role); err != nil {
		return err
	}
	return checkPassword("/password", n.Password)
}

func checkDisplayName(name string) error {
	if utf8.RuneCountInString(name) > maxUserName {
		return invalid("/display_name", "maxLength", "at most %d characters", maxUserName)
	}
	return nil
}

func checkRole(r Role) error {
	if r != RoleAdmin && r != RoleUser {
		return invalid("/role", "enum", "the role must be admin or user")
	}
	return nil
}

func checkPassword(path, password string) error {
	switch n := utf8.RuneCountInString(password); {
	case n < minPassword:
		return invalid(path, "minLength", "use at least %d characters", minPassword)
	case n > maxPassword:
		return invalid(path, "maxLength", "use at most %d characters", maxPassword)
	}
	return nil
}

// CreateUser adds a user (FR-61).
func (s *Service) CreateUser(ctx context.Context, n NewUser) (User, error) {
	if err := requireAdmin(ctx); err != nil {
		return User{}, err
	}
	if s.auth == nil {
		return User{}, errNoAuth
	}
	if err := checkNewUser(&n); err != nil {
		return User{}, err
	}
	u, err := s.auth.CreateUser(ctx, n)
	if err == nil {
		s.log.Info("user created", "user", u.ID, "role", u.Role)
	}
	return u, wrapAuth(err, "user")
}

// UpdateUser changes a user's display name or role; nil keeps it.
func (s *Service) UpdateUser(ctx context.Context, id string, displayName *string, role *Role) (User, error) {
	if err := requireAdmin(ctx); err != nil {
		return User{}, err
	}
	if s.auth == nil {
		return User{}, errNoAuth
	}
	if displayName != nil {
		name := strings.TrimSpace(*displayName)
		displayName = &name
		if err := checkDisplayName(name); err != nil {
			return User{}, err
		}
	}
	if role != nil {
		if err := checkRole(*role); err != nil {
			return User{}, err
		}
	}
	u, err := s.auth.UpdateUser(ctx, id, displayName, role)
	return u, wrapAuth(err, "user")
}

// DeleteUser deletes a user; their sessions and tokens stop working.
func (s *Service) DeleteUser(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	if s.auth == nil {
		return errNoAuth
	}
	err := s.auth.DeleteUser(ctx, id)
	if err == nil {
		s.log.Info("user deleted", "user", id)
	}
	return wrapAuth(err, "user")
}

// SetPassword changes a password: one's own with the current one, or for
// admins another user's without it. The user's other sessions end.
func (s *Service) SetPassword(ctx context.Context, id, current, password string, c Client) error {
	p := PrincipalOf(ctx)
	own := id == p.UserID
	if !own {
		if err := requireAdmin(ctx); err != nil {
			return err
		}
	}
	if s.auth == nil {
		return errNoAuth
	}
	if err := checkPassword("/new_password", password); err != nil {
		return err
	}
	keep := ""
	if own {
		keep = p.SessionID
		switch err := s.auth.CheckPassword(ctx, id, current, c); {
		case errors.Is(err, auth.ErrBadCredentials):
			// Not 401: the session is fine, only the field is wrong.
			return invalid("/current_password", "refused", "the current password is wrong")
		case err != nil:
			return wrapAuth(err, "user")
		}
	}
	return wrapAuth(s.auth.SetPassword(ctx, id, password, keep), "user")
}

// Tokens returns every API token (FR-63).
func (s *Service) Tokens(ctx context.Context) ([]Token, error) {
	if err := requireAdmin(ctx); err != nil {
		return nil, err
	}
	if s.auth == nil {
		return nil, errNoAuth
	}
	return s.auth.Tokens(), nil
}

// CreateToken makes an API token acting as userID, or as the caller if it
// is empty. It works through remote access only if remoteAllowed. The
// returned secret can't be read again.
func (s *Service) CreateToken(ctx context.Context, name, userID string, remoteAllowed bool) (string, Token, error) {
	if err := requireAdmin(ctx); err != nil {
		return "", Token{}, err
	}
	if s.auth == nil {
		return "", Token{}, errNoAuth
	}
	name = strings.TrimSpace(name)
	if n := utf8.RuneCountInString(name); n < 1 || n > maxTokenName {
		return "", Token{}, invalid("/name", "minLength", "the name must have 1 to %d characters", maxTokenName)
	}
	if userID == "" {
		userID = PrincipalOf(ctx).UserID
	}
	if _, ok := s.auth.User(userID); !ok {
		return "", Token{}, invalid("/user_id", CodeNotFound, "no such user")
	}
	secret, k, err := s.auth.CreateToken(ctx, userID, name, remoteAllowed)
	if err == nil {
		s.log.Info("api token created", "token_id", k.ID, "user", userID, "remote_allowed", remoteAllowed)
	}
	return secret, k, wrapAuth(err, "token")
}

// RevokeToken deletes an API token.
func (s *Service) RevokeToken(ctx context.Context, id string) error {
	if err := requireAdmin(ctx); err != nil {
		return err
	}
	if s.auth == nil {
		return errNoAuth
	}
	return wrapAuth(s.auth.RevokeToken(ctx, id), "token")
}

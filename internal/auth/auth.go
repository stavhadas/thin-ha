package auth

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/ids"
	"github.com/stavhadas/thin-ha/internal/store"
)

// Role is a user role (FR-61).
type Role string

// Roles.
const (
	RoleAdmin Role = "admin"
	RoleUser  Role = "user"
)

const (
	// SessionIdle is how long a session lives without being used (FR-62).
	SessionIdle = 30 * 24 * time.Hour
	// RemoteSessionIdle is the same for a remote session (FR-67).
	RemoteSessionIdle = 7 * 24 * time.Hour
	// TokenPrefix starts every API token secret.
	TokenPrefix = "thha_"

	flushEvery   = time.Hour // how far last_seen and last_used on disk may lag (G-07)
	maxUserAgent = 256
)

// Errors of the Manager.
var (
	ErrBadCredentials = errors.New("wrong username or password")
	ErrNotFound       = errors.New("not found")
	ErrLastAdmin      = errors.New("this is the last admin")
	ErrUsernameTaken  = errors.New("username taken")
	ErrUsersExist     = errors.New("a user already exists")
)

// LockedError is a login refused because of too many failures.
type LockedError struct{ RetryAfter time.Duration }

func (e *LockedError) Error() string { return "too many failed logins" }

// User is a person who can log in.
type User struct {
	ID, Username, DisplayName string
	Role                      Role
	CreatedAt                 time.Time
}

// Session is one login.
type Session struct {
	ID, UserID          string
	CreatedAt, LastSeen time.Time
	UserAgent, IP       string
	Remote              bool // started through remote access; works only there
}

// Token is an API token, without its secret.
type Token struct {
	ID, UserID, Name string
	CreatedAt        time.Time
	LastUsed         time.Time // zero: never
	RemoteAllowed    bool      // also works through remote access
}

// Client is where a login comes from.
type Client struct {
	IP, UserAgent string
	Remote        bool // came in on the remote listener
}

// Principal is who a request acts for: a user, through a session or a token.
type Principal struct {
	UserID    string
	Role      Role
	SessionID string
	TokenID   string
	Remote    bool // came in on the remote listener
	watch     *watch
}

// watch tells long-lived connections that a principal has changed.
type watch struct {
	done    chan struct{}
	revoked bool // set before done is closed
}

func newWatch() *watch { return &watch{done: make(chan struct{})} }

func (w *watch) end(revoked bool) {
	w.revoked = revoked
	close(w.done)
}

// Done is closed when the principal no longer holds: its session or token
// was revoked or expired, or the user was deleted or changed role.
func (p Principal) Done() <-chan struct{} {
	if p.watch == nil {
		return nil
	}
	return p.watch.done
}

// Revoked reports, once Done is closed, whether the session or token is
// gone. If not, only the role changed and authenticating again works.
func (p Principal) Revoked() bool { return p.watch != nil && p.watch.revoked }

// Store keeps users, sessions and tokens (internal/store).
type Store interface {
	Users(ctx context.Context) ([]store.UserRow, error)
	Sessions(ctx context.Context) ([]store.SessionRow, error)
	Tokens(ctx context.Context) ([]store.TokenRow, error)
	InsertUser(ctx context.Context, u store.UserRow) error
	UpdateUser(ctx context.Context, id, displayName, role string) error
	DeleteUser(ctx context.Context, id string) error
	SetPassword(ctx context.Context, userID, pwHash, keepSession string) error
	InsertSession(ctx context.Context, s store.SessionRow) error
	DeleteSessions(ctx context.Context, ids ...string) error
	InsertToken(ctx context.Context, k store.TokenRow) error
	DeleteToken(ctx context.Context, id string) error
	TouchAuth(ctx context.Context, sessions, tokens map[string]int64) error
}

// Options configures a Manager.
type Options struct {
	Store Store
	Clock clock.Clock
	// Params are the password hash costs; the zero value is DefaultParams.
	Params Params
	Logger *slog.Logger
}

// entry is a live session or token.
type entry[T any] struct {
	v       T
	hash    string
	used    time.Time
	written time.Time // the last use on disk
	watch   *watch
}

// Manager authenticates requests and manages users, sessions and tokens.
// It is safe for concurrent use.
type Manager struct {
	store  Store
	clk    clock.Clock
	log    *slog.Logger
	params Params
	limit  limits
	decoy  string // hash checked for unknown usernames, so they take as long

	// edit serialises logins and changes. Only one password is hashed at a
	// time, which bounds the memory logins use (32 MiB each).
	edit sync.Mutex

	mu sync.Mutex // guards the fields below and the entries
	// remoteAdmin lets admins act as admins remotely. It is off until
	// SetRemoteAdmin says otherwise.
	remoteAdmin bool
	users       map[string]User
	sessions    map[string]*entry[Session] // by secret hash
	tokens      map[string]*entry[Token]   // by secret hash
}

// New loads the users, sessions and tokens.
func New(ctx context.Context, opts Options) (*Manager, error) {
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	m := &Manager{store: opts.Store, clk: opts.Clock, log: opts.Logger, params: opts.Params, limit: newLimits(opts.Clock),
		users: map[string]User{}, sessions: map[string]*entry[Session]{}, tokens: map[string]*entry[Token]{}}
	if m.params == (Params{}) {
		m.params = DefaultParams
	}
	m.decoy = decoyHash(m.params)
	users, err := m.store.Users(ctx)
	if err != nil {
		return nil, err
	}
	for _, u := range users {
		m.users[u.ID] = User{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: Role(u.Role), CreatedAt: time.UnixMilli(u.CreatedAt)}
	}
	sessions, err := m.store.Sessions(ctx)
	if err != nil {
		return nil, err
	}
	for _, s := range sessions {
		seen := time.UnixMilli(s.LastSeen)
		m.sessions[s.IDHash] = &entry[Session]{hash: s.IDHash, used: seen, written: seen, watch: newWatch(),
			v: Session{ID: s.ID, UserID: s.UserID, CreatedAt: time.UnixMilli(s.CreatedAt), UserAgent: s.UserAgent, IP: s.IP, Remote: s.Remote}}
	}
	tokens, err := m.store.Tokens(ctx)
	if err != nil {
		return nil, err
	}
	for _, k := range tokens {
		e := &entry[Token]{hash: k.TokenHash, watch: newWatch(),
			v: Token{ID: k.ID, UserID: k.UserID, Name: k.Name, CreatedAt: time.UnixMilli(k.CreatedAt), RemoteAllowed: k.RemoteAllowed}}
		if k.LastUsed != 0 {
			e.used = time.UnixMilli(k.LastUsed)
			e.written = e.used
		}
		m.tokens[k.TokenHash] = e
	}
	return m, nil
}

// Run writes when sessions and tokens were last used and drops expired
// sessions, every hour and when ctx ends. A failed write is logged: the hub
// keeps running and the next round tries again.
func (m *Manager) Run(ctx context.Context) error {
	for {
		m.logErr(ctx, m.expire(ctx))
		select {
		case <-ctx.Done():
			return m.flush(context.WithoutCancel(ctx))
		case <-m.clk.After(flushEvery):
		}
		m.logErr(ctx, m.flush(ctx))
		m.limit.purge()
	}
}

func (m *Manager) logErr(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil {
		m.log.Error("session upkeep failed", "err", err)
	}
}

// flush writes the last use of every session and token used since the last
// flush.
func (m *Manager) flush(ctx context.Context) error {
	sessions, tokens := map[string]int64{}, map[string]int64{}
	m.mu.Lock()
	for _, e := range m.sessions {
		if e.used.After(e.written) {
			sessions[e.v.ID], e.written = e.used.UnixMilli(), e.used
		}
	}
	for _, e := range m.tokens {
		if e.used.After(e.written) {
			tokens[e.v.ID], e.written = e.used.UnixMilli(), e.used
		}
	}
	m.mu.Unlock()
	if len(sessions)+len(tokens) == 0 {
		return nil
	}
	return m.store.TouchAuth(ctx, sessions, tokens)
}

// expire revokes the sessions that were idle too long.
func (m *Manager) expire(ctx context.Context) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	if err := m.sync(ctx); err != nil {
		return err
	}
	return m.revoke(ctx, func(e *entry[Session]) bool { return m.idle(e) })
}

// sync ends the sessions that are gone from the database: `thin-ha
// reset-password` deletes them from outside. The caller holds m.edit, so no
// session is being added.
func (m *Manager) sync(ctx context.Context) error {
	rows, err := m.store.Sessions(ctx)
	if err != nil {
		return err
	}
	live := map[string]bool{}
	for _, s := range rows {
		live[s.ID] = true
	}
	m.drop(func(e *entry[Session]) bool { return !live[e.v.ID] }, nil)
	return nil
}

func (m *Manager) idle(e *entry[Session]) bool {
	limit := SessionIdle
	if e.v.Remote {
		limit = RemoteSessionIdle
	}
	return m.clk.Now().Sub(e.used) >= limit
}

// role returns the role a user acts with. The caller holds m.mu.
func (m *Manager) role(userID string, remote bool) Role {
	r := m.users[userID].Role
	if remote && r == RoleAdmin && !m.remoteAdmin {
		return RoleUser
	}
	return r
}

// SetRemoteAdmin says whether admins keep their role when they come in
// through remote access (FR-67). A change ends the open connections it
// concerns, which then come back with the new role.
func (m *Manager) SetRemoteAdmin(on bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.remoteAdmin == on {
		return
	}
	m.remoteAdmin = on
	for _, e := range m.sessions {
		if e.v.Remote && m.users[e.v.UserID].Role == RoleAdmin {
			e.renew()
		}
	}
	for _, e := range m.tokens {
		if e.v.RemoteAllowed && m.users[e.v.UserID].Role == RoleAdmin {
			e.renew()
		}
	}
}

// renew ends the connections of e, which may connect again.
func (e *entry[T]) renew() {
	e.watch.end(false)
	e.watch = newWatch()
}

// revoke deletes the sessions matching cond. The caller holds m.edit.
func (m *Manager) revoke(ctx context.Context, cond func(*entry[Session]) bool) error {
	var list []string
	m.mu.Lock()
	for _, e := range m.sessions {
		if cond(e) {
			list = append(list, e.v.ID)
		}
	}
	m.mu.Unlock()
	if len(list) == 0 {
		return nil
	}
	if err := m.store.DeleteSessions(ctx, list...); err != nil {
		return err
	}
	m.drop(func(e *entry[Session]) bool { return slices.Contains(list, e.v.ID) }, nil)
	return nil
}

// drop forgets sessions and tokens that are already deleted from the store
// and tells their connections.
func (m *Manager) drop(session func(*entry[Session]) bool, token func(*entry[Token]) bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for h, e := range m.sessions {
		if session != nil && session(e) {
			delete(m.sessions, h)
			e.watch.end(true)
		}
	}
	for h, e := range m.tokens {
		if token != nil && token(e) {
			delete(m.tokens, h)
			e.watch.end(true)
		}
	}
}

func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// newSecret returns 256 random bits as base64url.
func newSecret() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand never fails (Go 1.24+)
	return base64.RawURLEncoding.EncodeToString(b)
}

// Login checks a username and password and starts a session. It returns
// the cookie value. Errors: ErrBadCredentials, *LockedError.
func (m *Manager) Login(ctx context.Context, username, password string, c Client) (string, User, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	// Checked under the lock, so parallel guesses can't get past the limit.
	try := m.limit.attempt(c, username)
	if d := try.wait(); d > 0 {
		return "", User{}, &LockedError{RetryAfter: d}
	}
	// Read from the database, so `thin-ha reset-password` works while the
	// hub runs.
	rows, err := m.store.Users(ctx)
	if err != nil {
		return "", User{}, err
	}
	id, hash := "", m.decoy
	for _, r := range rows {
		if r.Username == strings.ToLower(username) {
			id, hash = r.ID, r.PwHash
		}
	}
	ok, err := verifyPassword(password, hash)
	if err != nil {
		return "", User{}, fmt.Errorf("user %s: %w", id, err)
	}
	u, known := m.User(id)
	if !ok || !known {
		try.fail()
		return "", User{}, ErrBadCredentials
	}
	if err := m.sync(ctx); err != nil {
		return "", User{}, err
	}
	secret, err := m.startSession(ctx, u.ID, c)
	m.mu.Lock()
	u.Role = m.role(u.ID, c.Remote)
	m.mu.Unlock()
	return secret, u, err
}

// startSession saves a new session. The caller holds m.edit.
func (m *Manager) startSession(ctx context.Context, userID string, c Client) (string, error) {
	now := m.clk.Now()
	secret := newSecret()
	s := Session{ID: ids.New("ses_", now), UserID: userID, CreatedAt: now, UserAgent: truncate(c.UserAgent, maxUserAgent), IP: c.IP, Remote: c.Remote}
	e := &entry[Session]{v: s, hash: hashSecret(secret), used: now, written: now, watch: newWatch()}
	if err := m.store.InsertSession(ctx, store.SessionRow{ID: s.ID, IDHash: e.hash, UserID: s.UserID,
		CreatedAt: now.UnixMilli(), LastSeen: now.UnixMilli(), UserAgent: s.UserAgent, IP: s.IP, Remote: s.Remote}); err != nil {
		return "", err
	}
	m.mu.Lock()
	m.sessions[e.hash] = e
	m.mu.Unlock()
	return secret, nil
}

func truncate(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// Session authenticates a session cookie and marks the session used. A
// session works only on the side it was started on: the LAN, or remote.
func (m *Manager) Session(secret string, remote bool) (Principal, bool) {
	h := hashSecret(secret)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.sessions[h]
	if !ok || m.idle(e) || e.v.Remote != remote {
		return Principal{}, false
	}
	e.used = m.clk.Now()
	return Principal{UserID: e.v.UserID, Role: m.role(e.v.UserID, remote), SessionID: e.v.ID, Remote: remote, watch: e.watch}, true
}

// Token authenticates an API token and marks it used. Remotely, only the
// tokens an admin allowed there work.
func (m *Manager) Token(secret string, remote bool) (Principal, bool) {
	if !strings.HasPrefix(secret, TokenPrefix) {
		return Principal{}, false
	}
	h := hashSecret(secret)
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.tokens[h]
	if !ok || remote && !e.v.RemoteAllowed {
		return Principal{}, false
	}
	e.used = m.clk.Now()
	return Principal{UserID: e.v.UserID, Role: m.role(e.v.UserID, remote), TokenID: e.v.ID, Remote: remote, watch: e.watch}, true
}

// Touch marks a principal's session or token used: a WebSocket that is
// open for weeks keeps its session alive.
func (m *Manager) Touch(p Principal) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.sessions {
		if e.v.ID == p.SessionID {
			e.used = m.clk.Now()
		}
	}
	for _, e := range m.tokens {
		if e.v.ID == p.TokenID {
			e.used = m.clk.Now()
		}
	}
}

// User returns a user by ID.
func (m *Manager) User(id string) (User, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	u, ok := m.users[id]
	return u, ok
}

// Users returns every user, oldest first.
func (m *Manager) Users() []User {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]User, 0, len(m.users))
	for _, u := range m.users {
		out = append(out, u)
	}
	slices.SortFunc(out, func(a, b User) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return out
}

// Sessions returns a user's live sessions, last used first.
func (m *Manager) Sessions(userID string) []Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Session
	for _, e := range m.sessions {
		if e.v.UserID == userID && !m.idle(e) {
			s := e.v
			s.LastSeen = e.used
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b Session) int {
		return cmp.Or(b.LastSeen.Compare(a.LastSeen), strings.Compare(b.ID, a.ID))
	})
	return out
}

// SessionOwner returns the user of a session.
func (m *Manager) SessionOwner(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.sessions {
		if e.v.ID == id {
			return e.v.UserID, true
		}
	}
	return "", false
}

// RevokeSession ends a session. An unknown one is ErrNotFound.
func (m *Manager) RevokeSession(ctx context.Context, id string) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	if _, ok := m.SessionOwner(id); !ok {
		return ErrNotFound
	}
	return m.revoke(ctx, func(e *entry[Session]) bool { return e.v.ID == id })
}

// NewUser is a user to create.
type NewUser struct {
	Username, DisplayName, Password string
	Role                            Role
}

// CreateUser adds a user. Errors: ErrUsernameTaken.
func (m *Manager) CreateUser(ctx context.Context, n NewUser) (User, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	return m.create(ctx, n)
}

// CreateFirstAdmin adds an admin and logs them in, only while there are no
// users (ErrUsersExist, FR-60).
func (m *Manager) CreateFirstAdmin(ctx context.Context, n NewUser, c Client) (string, User, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	if len(m.Users()) > 0 {
		return "", User{}, ErrUsersExist
	}
	n.Role = RoleAdmin
	u, err := m.create(ctx, n)
	if err != nil {
		return "", User{}, err
	}
	secret, err := m.startSession(ctx, u.ID, c)
	return secret, u, err
}

func (m *Manager) create(ctx context.Context, n NewUser) (User, error) {
	for _, u := range m.Users() {
		if u.Username == n.Username {
			return User{}, ErrUsernameTaken
		}
	}
	now := m.clk.Now()
	u := User{ID: ids.New("usr_", now), Username: n.Username, DisplayName: cmp.Or(n.DisplayName, n.Username), Role: n.Role,
		CreatedAt: time.UnixMilli(now.UnixMilli())}
	if err := m.store.InsertUser(ctx, store.UserRow{ID: u.ID, Username: u.Username, DisplayName: u.DisplayName, Role: string(u.Role),
		PwHash: HashPassword(n.Password, m.params), CreatedAt: now.UnixMilli()}); err != nil {
		return User{}, err
	}
	m.mu.Lock()
	m.users[u.ID] = u
	m.mu.Unlock()
	return u, nil
}

// lastAdmin reports whether id is the only admin.
func (m *Manager) lastAdmin(id string) bool {
	for _, u := range m.Users() {
		if u.Role == RoleAdmin && u.ID != id {
			return false
		}
	}
	return true
}

// UpdateUser changes a user's display name or role; nil keeps it. A role
// change ends the user's open connections, which then come back with the
// new role. Errors: ErrNotFound, ErrLastAdmin.
func (m *Manager) UpdateUser(ctx context.Context, id string, displayName *string, role *Role) (User, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	u, ok := m.User(id)
	if !ok {
		return User{}, ErrNotFound
	}
	before := u.Role
	if displayName != nil {
		u.DisplayName = cmp.Or(*displayName, u.Username)
	}
	if role != nil {
		u.Role = *role
	}
	if before == RoleAdmin && u.Role != RoleAdmin && m.lastAdmin(id) {
		return User{}, ErrLastAdmin
	}
	if err := m.store.UpdateUser(ctx, id, u.DisplayName, string(u.Role)); err != nil {
		return User{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.users[id] = u
	if u.Role != before {
		for _, e := range m.sessions {
			if e.v.UserID == id {
				e.renew()
			}
		}
		for _, e := range m.tokens {
			if e.v.UserID == id {
				e.renew()
			}
		}
	}
	return u, nil
}

// DeleteUser deletes a user with their sessions and tokens. Errors:
// ErrNotFound, ErrLastAdmin.
func (m *Manager) DeleteUser(ctx context.Context, id string) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	u, ok := m.User(id)
	if !ok {
		return ErrNotFound
	}
	if u.Role == RoleAdmin && m.lastAdmin(id) {
		return ErrLastAdmin
	}
	if err := m.store.DeleteUser(ctx, id); err != nil {
		return err
	}
	m.mu.Lock()
	delete(m.users, id)
	m.mu.Unlock()
	m.drop(func(e *entry[Session]) bool { return e.v.UserID == id }, func(e *entry[Token]) bool { return e.v.UserID == id })
	return nil
}

// CheckPassword checks a user's current password under the same limit as a
// login, so a stolen session can't be used to guess it.
func (m *Manager) CheckPassword(ctx context.Context, id, password string, c Client) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	u, _ := m.User(id)
	try := m.limit.attempt(c, u.Username)
	if d := try.wait(); d > 0 {
		return &LockedError{RetryAfter: d}
	}
	rows, err := m.store.Users(ctx)
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.ID != id {
			continue
		}
		ok, err := verifyPassword(password, r.PwHash)
		if err != nil {
			return fmt.Errorf("user %s: %w", id, err)
		}
		if !ok {
			try.fail()
			return ErrBadCredentials
		}
		return nil
	}
	return ErrNotFound
}

// SetPassword changes a user's password and revokes their sessions except
// keepSession ("" keeps none). API tokens stay valid.
func (m *Manager) SetPassword(ctx context.Context, id, password, keepSession string) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	if _, ok := m.User(id); !ok {
		return ErrNotFound
	}
	if err := m.store.SetPassword(ctx, id, HashPassword(password, m.params), keepSession); err != nil {
		return err
	}
	m.drop(func(e *entry[Session]) bool { return e.v.UserID == id && e.v.ID != keepSession }, nil)
	return nil
}

// Tokens returns every API token, oldest first.
func (m *Manager) Tokens() []Token {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Token, 0, len(m.tokens))
	for _, e := range m.tokens {
		k := e.v
		k.LastUsed = e.used
		out = append(out, k)
	}
	slices.SortFunc(out, func(a, b Token) int {
		return cmp.Or(a.CreatedAt.Compare(b.CreatedAt), strings.Compare(a.ID, b.ID))
	})
	return out
}

// CreateToken makes an API token that acts as a user, on the LAN and, if
// remoteAllowed, through remote access. It returns the secret, which can't
// be read again. Errors: ErrNotFound.
func (m *Manager) CreateToken(ctx context.Context, userID, name string, remoteAllowed bool) (string, Token, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	if _, ok := m.User(userID); !ok {
		return "", Token{}, ErrNotFound
	}
	now := m.clk.Now()
	secret := TokenPrefix + newSecret()
	e := &entry[Token]{hash: hashSecret(secret), watch: newWatch(), v: Token{ID: ids.New("tok_", now), UserID: userID, Name: name, CreatedAt: now, RemoteAllowed: remoteAllowed}}
	if err := m.store.InsertToken(ctx, store.TokenRow{ID: e.v.ID, TokenHash: e.hash, UserID: userID, Name: name, CreatedAt: now.UnixMilli(), RemoteAllowed: remoteAllowed}); err != nil {
		return "", Token{}, err
	}
	m.mu.Lock()
	m.tokens[e.hash] = e
	m.mu.Unlock()
	return secret, e.v, nil
}

// RevokeToken deletes an API token. An unknown one is ErrNotFound.
func (m *Manager) RevokeToken(ctx context.Context, id string) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	if !slices.ContainsFunc(m.Tokens(), func(k Token) bool { return k.ID == id }) {
		return ErrNotFound
	}
	if err := m.store.DeleteToken(ctx, id); err != nil {
		return err
	}
	m.drop(nil, func(e *entry[Token]) bool { return e.v.ID == id })
	return nil
}

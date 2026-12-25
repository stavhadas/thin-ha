package auth

import (
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/migrations"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var (
	cheap = Params{Time: 1, MemoryKiB: 64, Threads: 1}
	start = time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	phone = Client{IP: "192.168.1.20", UserAgent: "Phone"}
	ctx   = context.Background()
)

const password = "correct horse"

type rig struct {
	*Manager
	t   *testing.T
	db  *store.DB
	clk *clock.Fake
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "a.db"), migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	r := &rig{t: t, db: db, clk: clock.NewFake(start)}
	r.reload()
	return r
}

// reload starts a new manager on the same database, as a restart does.
func (r *rig) reload() {
	r.t.Helper()
	m, err := New(ctx, Options{Store: r.db, Clock: r.clk, Params: cheap})
	if err != nil {
		r.t.Fatal(err)
	}
	r.Manager = m
}

func (r *rig) admin() (string, User) {
	r.t.Helper()
	secret, u, err := r.CreateFirstAdmin(ctx, NewUser{Username: "ana", Password: password}, phone)
	if err != nil {
		r.t.Fatal(err)
	}
	return secret, u
}

func (r *rig) user(name string, role Role) User {
	r.t.Helper()
	u, err := r.CreateUser(ctx, NewUser{Username: name, DisplayName: strings.ToUpper(name), Password: password, Role: role})
	if err != nil {
		r.t.Fatal(err)
	}
	return u
}

func (r *rig) login(name string) (string, Principal) {
	r.t.Helper()
	secret, _, err := r.Login(ctx, name, password, phone)
	if err != nil {
		r.t.Fatal(err)
	}
	p, ok := r.Session(secret, false)
	if !ok {
		r.t.Fatal("a new session must work")
	}
	return secret, p
}

func ended(p Principal) bool {
	select {
	case <-p.Done():
		return true
	default:
		return false
	}
}

func TestPasswordHash(t *testing.T) {
	a, b := HashPassword(password, cheap), HashPassword(password, cheap)
	if a == b || !strings.HasPrefix(a, "$argon2id$v=19$m=64,t=1,p=1$") || strings.Contains(a, password) {
		t.Fatalf("hashes %s %s", a, b)
	}
	if ok, err := verifyPassword(password, a); !ok || err != nil {
		t.Fatalf("right password: %v %v", ok, err)
	}
	if ok, err := verifyPassword(password+"x", a); ok || err != nil {
		t.Fatalf("wrong password: %v %v", ok, err)
	}
	for _, bad := range []string{"", "x", "$argon2id$v=18$m=64,t=1,p=1$a$b", "$argon2id$v=19$m=64,t=0,p=1$a$b", a[:len(a)-4],
		strings.Replace(a, "$v=19$m=64,t=1,p=1$", "$v=19$m=64,t=1,p=1$!", 1)} {
		if ok, err := verifyPassword(password, bad); ok || err == nil {
			t.Errorf("%q: %v %v", bad, ok, err)
		}
	}
}

// An unknown username must look like a wrong password: checked at the same
// cost, refused without an error.
func TestDecoyHash(t *testing.T) {
	d := decoyHash(cheap)
	if d == decoyHash(cheap) || len(d) != len(HashPassword(password, cheap)) {
		t.Fatalf("decoy %s", d)
	}
	if ok, err := verifyPassword(password, d); ok || err != nil {
		t.Fatalf("decoy: %v %v", ok, err)
	}
}

// BenchmarkHash shows what a login costs: about 250 ms on a Pi 4.
func BenchmarkHash(b *testing.B) {
	for b.Loop() {
		HashPassword(password, DefaultParams)
	}
}

func TestFirstAdminAndLogin(t *testing.T) {
	r := newRig(t)
	if _, _, err := r.Login(ctx, "admin", "admin", phone); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("no user can exist by default (G-19): %v", err)
	}
	secret, u := r.admin()
	if u.Role != RoleAdmin || u.DisplayName != "ana" {
		t.Fatalf("admin = %+v", u)
	}
	if p, ok := r.Session(secret, false); !ok || p.UserID != u.ID || p.Role != RoleAdmin || p.SessionID == "" {
		t.Fatalf("session = %+v %v", p, ok)
	}
	if _, _, err := r.CreateFirstAdmin(ctx, NewUser{Username: "eve", Password: password}, phone); !errors.Is(err, ErrUsersExist) {
		t.Fatalf("second first admin: %v", err)
	}
	if _, got, err := r.Login(ctx, "ANA", password, phone); err != nil || got.ID != u.ID {
		t.Fatalf("usernames ignore case: %v", err)
	}
	if _, _, err := r.Login(ctx, "ana", "nope", phone); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, ok := r.Session("nope", false); ok {
		t.Fatal("unknown cookie accepted")
	}
	// Neither the password nor the cookie is stored.
	users, _ := r.db.Users(ctx)
	sessions, _ := r.db.Sessions(ctx)
	if strings.Contains(users[0].PwHash, password) || sessions[0].IDHash == secret || len(sessions) != 2 {
		t.Fatalf("stored: %+v %+v", users, sessions)
	}
	// Everything survives a restart.
	r.reload()
	if p, ok := r.Session(secret, false); !ok || p.UserID != u.ID {
		t.Fatal("the session is gone after a restart")
	}
}

func TestSessionExpiresWhenIdle(t *testing.T) {
	r := newRig(t)
	r.admin()
	used, _ := r.login("ana")
	idle, idleP := r.login("ana")
	r.clk.Advance(SessionIdle - time.Hour)
	if _, ok := r.Session(used, false); !ok {
		t.Fatal("expired too early")
	}
	r.clk.Advance(time.Hour)
	if _, ok := r.Session(idle, false); ok {
		t.Fatal("an idle session must expire")
	}
	if _, ok := r.Session(used, false); !ok {
		t.Fatal("using a session keeps it alive")
	}
	if err := r.expire(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, _ := r.db.Sessions(ctx); len(rows) != 1 || !ended(idleP) || !idleP.Revoked() {
		t.Fatalf("expired sessions are deleted: %+v", rows)
	}
}

func TestLastUseIsWrittenHourly(t *testing.T) {
	r := newRig(t)
	secret, u := r.admin()
	tok, _, err := r.CreateToken(ctx, u.ID, "script", false)
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()
	waiting := func() {
		t.Helper()
		for r.clk.Pending() == 0 {
			runtime.Gosched()
		}
	}
	lastSeen := func() int64 { rows, _ := r.db.Sessions(ctx); return rows[0].LastSeen }

	waiting()
	r.clk.Advance(30 * time.Minute)
	p, _ := r.Session(secret, false)
	r.Token(tok, false)
	if got := lastSeen(); got != start.UnixMilli() {
		t.Fatalf("written right away: %d", got)
	}
	r.clk.Advance(30 * time.Minute)
	waiting() // the hourly round is over
	if got := lastSeen(); got != start.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("last_seen = %d", got)
	}
	if rows, _ := r.db.Tokens(ctx); rows[0].LastUsed != start.Add(30*time.Minute).UnixMilli() {
		t.Fatalf("last_used = %d", rows[0].LastUsed)
	}
	r.clk.Advance(time.Minute)
	r.Touch(p)
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if got := lastSeen(); got != start.Add(61*time.Minute).UnixMilli() {
		t.Fatalf("last_seen after stopping = %d", got)
	}
}

func TestLoginLockout(t *testing.T) {
	r := newRig(t)
	r.admin()
	fail := func(ip string) error {
		_, _, err := r.Login(ctx, "ana", "wrong", Client{IP: ip})
		return err
	}
	for i := range maxFailures {
		if err := fail("10.0.0.5"); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	// Locked now, also with the right password, but only for this address.
	var locked *LockedError
	_, u, err := r.Login(ctx, "ana", password, Client{IP: "10.0.0.5"})
	if !errors.As(err, &locked) || locked.RetryAfter != lockout || u.ID != "" {
		t.Fatalf("attempt 11: %v", err)
	}
	if _, _, err := r.Login(ctx, "ana", password, phone); err != nil {
		t.Fatalf("another address: %v", err)
	}
	r.clk.Advance(lockout - time.Second)
	if err := fail("10.0.0.5"); !errors.As(err, &locked) {
		t.Fatalf("before the lockout ends: %v", err)
	}
	r.clk.Advance(time.Second)
	if _, _, err := r.Login(ctx, "ana", password, Client{IP: "10.0.0.5"}); err != nil {
		t.Fatalf("after the lockout: %v", err)
	}
	// Failures older than five minutes don't count.
	for range maxFailures - 1 {
		_ = fail("10.0.0.6")
	}
	r.clk.Advance(failureWindow)
	if err := fail("10.0.0.6"); !errors.Is(err, ErrBadCredentials) {
		t.Fatal(err)
	}
	if err := fail("10.0.0.6"); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("old failures counted: %v", err)
	}
	r.clk.Advance(time.Hour)
	r.limit.purge()
	if len(r.limit.lan.by) != 0 {
		t.Fatalf("purge left %d", len(r.limit.lan.by))
	}
}

func TestLimitKey(t *testing.T) {
	for ip, want := range map[string]string{
		"10.0.0.5":                 "10.0.0.5",
		"::ffff:10.0.0.5":          "10.0.0.5",
		"2001:db8:1:2:aaaa::1":     "2001:db8:1:2::/64",
		"2001:db8:1:2:bbbb::9":     "2001:db8:1:2::/64",
		"fe80::1%eth0":             "fe80::/64",
		"":                         "",
		"something that isn't one": "something that isn't one",
	} {
		if got := limitKey(ip); got != want {
			t.Errorf("limitKey(%q) = %q, want %q", ip, got, want)
		}
	}
}

func TestUsers(t *testing.T) {
	r := newRig(t)
	_, ana := r.admin()
	r.clk.Advance(time.Second)
	ben := r.user("ben", RoleUser)
	if _, err := r.CreateUser(ctx, NewUser{Username: "ben", Password: password, Role: RoleUser}); !errors.Is(err, ErrUsernameTaken) {
		t.Fatalf("duplicate: %v", err)
	}
	if got := r.Users(); len(got) != 2 || got[0].ID != ana.ID || got[1].DisplayName != "BEN" {
		t.Fatalf("users = %+v", got)
	}

	// The last admin can't be demoted or deleted.
	user, admin, name := RoleUser, RoleAdmin, "Ana"
	if _, err := r.UpdateUser(ctx, ana.ID, nil, &user); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("demote: %v", err)
	}
	if err := r.DeleteUser(ctx, ana.ID); !errors.Is(err, ErrLastAdmin) {
		t.Fatalf("delete: %v", err)
	}
	if u, err := r.UpdateUser(ctx, ana.ID, &name, nil); err != nil || u.DisplayName != name || u.Role != RoleAdmin {
		t.Fatalf("rename = %+v %v", u, err)
	}

	// A role change ends open connections, but not the session.
	secret, p := r.login("ben")
	tok, _, err := r.CreateToken(ctx, ben.ID, "script", false)
	if err != nil {
		t.Fatal(err)
	}
	tp, _ := r.Token(tok, false)
	if _, err := r.UpdateUser(ctx, ben.ID, nil, &admin); err != nil {
		t.Fatal(err)
	}
	if !ended(p) || p.Revoked() || !ended(tp) || tp.Revoked() {
		t.Fatal("a role change must end connections without revoking")
	}
	p, ok := r.Session(secret, false)
	if !ok || p.Role != RoleAdmin || ended(p) {
		t.Fatalf("after the role change: %+v %v", p, ok)
	}

	// With a second admin the first can go, with everything of theirs.
	anaSecret, anaP := r.login("ana")
	if err := r.DeleteUser(ctx, ana.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Session(anaSecret, false); ok || !ended(anaP) || !anaP.Revoked() {
		t.Fatal("a deleted user's session still works")
	}
	if _, _, err := r.Login(ctx, "ana", password, phone); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("a deleted user logs in: %v", err)
	}
	for _, err := range []error{
		r.DeleteUser(ctx, ana.ID),
		r.SetPassword(ctx, ana.ID, password, ""),
		r.CheckPassword(ctx, ana.ID, password, Client{IP: "x"}),
		func() error { _, err := r.UpdateUser(ctx, ana.ID, &name, nil); return err }(),
		func() error { _, _, err := r.CreateToken(ctx, ana.ID, "x", false); return err }(),
	} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("unknown user: %v", err)
		}
	}
}

func TestSessionsAndPassword(t *testing.T) {
	r := newRig(t)
	_, ana := r.admin()
	r.clk.Advance(time.Second)
	keep, keepP := r.login("ana")
	r.clk.Advance(time.Second)
	other, otherP := r.login("ana")

	list := r.Sessions(ana.ID)
	if len(list) != 3 || list[0].ID != otherP.SessionID || list[0].UserAgent != "Phone" || list[0].IP != phone.IP {
		t.Fatalf("sessions = %+v", list)
	}
	if err := r.CheckPassword(ctx, ana.ID, "wrong", Client{IP: "10.0.0.9"}); !errors.Is(err, ErrBadCredentials) {
		t.Fatal(err)
	}
	if err := r.CheckPassword(ctx, ana.ID, password, Client{IP: "10.0.0.9"}); err != nil {
		t.Fatal(err)
	}
	if err := r.SetPassword(ctx, ana.ID, "a new password", keepP.SessionID); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Session(other, false); ok || !ended(otherP) {
		t.Fatal("a new password must end the other sessions")
	}
	if _, ok := r.Session(keep, false); !ok || ended(keepP) {
		t.Fatal("the session that changed the password must stay")
	}
	if _, _, err := r.Login(ctx, "ana", password, phone); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("the old password works: %v", err)
	}

	if err := r.RevokeSession(ctx, keepP.SessionID); err != nil {
		t.Fatal(err)
	}
	if err := r.RevokeSession(ctx, keepP.SessionID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	if rows, _ := r.db.Sessions(ctx); len(rows) != 0 || !keepP.Revoked() {
		t.Fatalf("sessions left: %+v", rows)
	}
	// Guessing the current password is limited like a login.
	for range maxFailures {
		_ = r.CheckPassword(ctx, ana.ID, "wrong", Client{IP: "10.0.0.9"})
	}
	var locked *LockedError
	if err := r.CheckPassword(ctx, ana.ID, "a new password", Client{IP: "10.0.0.9"}); !errors.As(err, &locked) || locked.Error() == "" {
		t.Fatalf("no lockout: %v", err)
	}
}

// TestPasswordResetWhileRunning: `thin-ha reset-password` writes the
// database of a running hub.
func TestPasswordResetWhileRunning(t *testing.T) {
	r := newRig(t)
	stolen, _ := r.admin()
	r.user("ben", RoleUser)
	ben, _ := r.login("ben")
	if _, err := ResetPassword(ctx, r.db, "nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown user: %v", err)
	}
	pw, err := ResetPassword(ctx, r.db, "Ana")
	if err != nil || len(pw) != 16 {
		t.Fatalf("ResetPassword = %q, %v", pw, err)
	}
	if _, _, err := r.Login(ctx, "ana", password, phone); !errors.Is(err, ErrBadCredentials) {
		t.Fatalf("the old password still works: %v", err)
	}
	if _, _, err := r.Login(ctx, "ana", pw, phone); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Session(stolen, false); ok {
		t.Error("the session from before the reset still works")
	}
	if _, ok := r.Session(ben, false); !ok {
		t.Error("another user's session ended")
	}
}

func TestTokens(t *testing.T) {
	r := newRig(t)
	_, ana := r.admin()
	secret, tok, err := r.CreateToken(ctx, ana.ID, "Node-RED", false)
	if err != nil || !strings.HasPrefix(secret, "thha_") {
		t.Fatalf("%q %v", secret, err)
	}
	if list := r.Tokens(); len(list) != 1 || !list[0].LastUsed.IsZero() {
		t.Fatalf("tokens = %+v", list)
	}
	p, ok := r.Token(secret, false)
	if !ok || p.TokenID != tok.ID || p.SessionID != "" || p.Role != RoleAdmin {
		t.Fatalf("principal = %+v %v", p, ok)
	}
	r.clk.Advance(time.Minute)
	r.Touch(p)
	if list := r.Tokens(); !list[0].LastUsed.Equal(r.clk.Now()) {
		t.Fatalf("last used = %v", list[0].LastUsed)
	}
	for _, bad := range []string{"", "thha_x", strings.TrimPrefix(secret, "thha_")} {
		if _, ok := r.Token(bad, false); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	if err := r.flush(ctx); err != nil {
		t.Fatal(err)
	}
	r.reload()
	if p, ok = r.Token(secret, false); !ok {
		t.Fatal("the token is gone after a restart")
	}
	if err := r.RevokeToken(ctx, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Token(secret, false); ok || !ended(p) || !p.Revoked() {
		t.Fatal("a revoked token works")
	}
	if err := r.RevokeToken(ctx, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	if (Principal{}).Done() != nil {
		t.Fatal("a principal without a watch never ends")
	}
}

func TestStoreErrors(t *testing.T) {
	r := newRig(t)
	secret, ana := r.admin()
	tok, _, _ := r.CreateToken(ctx, ana.ID, "x", false)
	p, _ := r.Session(secret, false)
	k, _ := r.Token(tok, false)
	if err := r.db.Close(); err != nil {
		t.Fatal(err)
	}
	r.clk.Advance(time.Minute)
	r.Touch(p)
	name := "x"
	_, newErr := New(ctx, Options{Store: r.db, Clock: r.clk, Params: cheap})
	_, _, loginErr := r.Login(ctx, "ana", password, phone)
	_, createErr := r.CreateUser(ctx, NewUser{Username: "z", Password: password, Role: RoleUser})
	_, updateErr := r.UpdateUser(ctx, ana.ID, &name, nil)
	_, _, tokenErr := r.CreateToken(ctx, ana.ID, "y", false)
	for what, err := range map[string]error{"new": newErr, "login": loginErr, "create": createErr, "update": updateErr, "token": tokenErr,
		"flush": r.flush(ctx), "revoke": r.RevokeSession(ctx, p.SessionID), "revoke token": r.RevokeToken(ctx, k.TokenID),
		"password": r.SetPassword(ctx, ana.ID, password, ""), "check": r.CheckPassword(ctx, ana.ID, password, Client{IP: ""})} {
		if err == nil {
			t.Errorf("%s: no error from a closed database", what)
		}
	}
	// A failed change changes nothing.
	if _, ok := r.Session(secret, false); !ok || len(r.Users()) != 1 || len(r.Tokens()) != 1 {
		t.Fatal("memory and disk disagree")
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("aé\xff", 2); got != "a" {
		t.Fatalf("truncate = %q", got)
	}
}

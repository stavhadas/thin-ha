package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/auth"
	"github.com/stavhadas/thin-ha/internal/system"
)

// withAuth gives the rig's service users and settings.
func withAuth(t *testing.T, r *rig) *auth.Manager {
	t.Helper()
	m, err := auth.New(context.Background(), auth.Options{Store: r.svc.db, Clock: r.clk, Params: auth.Params{Time: 1, MemoryKiB: 64, Threads: 1}})
	if err != nil {
		t.Fatal(err)
	}
	r.svc.auth = m
	r.svc.settings = system.NewManager(r.svc.db, nil)
	return m
}

var here = Client{IP: "10.0.0.2", UserAgent: "test"}

// TestNoPrincipalNoAdmin: a caller that doesn't say who it is gets nothing
// that needs a role.
func TestNoPrincipalNoAdmin(t *testing.T) {
	r := start(t)
	withAuth(t, r)
	for name, ctx := range map[string]context.Context{"nobody": context.Background(),
		"a user": WithPrincipal(context.Background(), Principal{UserID: "usr_1", Role: RoleUser})} {
		name1 := "x"
		_, users := r.svc.Users(ctx)
		_, create := r.svc.CreateUser(ctx, NewUser{})
		_, update := r.svc.UpdateUser(ctx, "usr_2", &name1, nil)
		_, tokens := r.svc.Tokens(ctx)
		_, _, token := r.svc.CreateToken(ctx, "x", "", false)
		_, sessions := r.svc.Sessions(ctx, "usr_2")
		_, settings := r.svc.UpdateSettings(ctx, []byte(`{}`), "")
		for what, err := range map[string]error{"users": users, "create": create, "update": update, "delete": r.svc.DeleteUser(ctx, "usr_2"),
			"password": r.svc.SetPassword(ctx, "usr_2", "", "0123456789", here), "tokens": tokens, "token": token, "revoke token": r.svc.RevokeToken(ctx, "x"),
			"sessions": sessions, "revoke session": r.svc.RevokeSession(ctx, "ses_x"), "settings": settings,
			"location": r.svc.SetOnboardingLocation(ctx, system.Location{}, "UTC", ""), "complete": r.svc.CompleteOnboarding(ctx),
			"credential": r.svc.SetAdapterCredential(ctx, "sensibo", "x"), "remove credential": r.svc.RemoveAdapterCredential(ctx, "sensibo")} {
			if CodeOf(err) != CodeForbidden {
				t.Errorf("%s as %s: %v", what, name, err)
			}
		}
	}
	if _, err := r.svc.Me(context.Background()); CodeOf(err) != CodeUnauthenticated {
		t.Errorf("me: %v", err)
	}
}

func TestFirstAdminThenLogin(t *testing.T) {
	r := start(t)
	withAuth(t, r)
	ctx := context.Background()
	if o, err := r.svc.Onboarding(ctx); err != nil || o.AdminCreated || o.LocationSet || o.Completed || !o.CoordinatorDetected {
		t.Fatalf("onboarding = %+v %v", o, err)
	}
	secret, u, err := r.svc.CreateFirstAdmin(ctx, NewUser{Username: "ana", DisplayName: " Ana ", Password: "correct horse", Role: RoleUser}, here)
	if err != nil || u.Role != RoleAdmin || u.DisplayName != "Ana" {
		t.Fatalf("admin = %+v %v", u, err)
	}
	p, ok := r.svc.AuthenticateSession(secret, false)
	if !ok {
		t.Fatal("no session")
	}
	ctx = WithPrincipal(ctx, p)
	if src := SourceOf(ctx); src.Kind != "user" || src.ID != u.ID {
		t.Fatalf("source = %+v", src)
	}
	if me, err := r.svc.Me(ctx); err != nil || me.ID != u.ID {
		t.Fatalf("me = %+v %v", me, err)
	}
	if err := r.svc.SetOnboardingLocation(ctx, system.Location{Latitude: 91}, "UTC", "metric"); CodeOf(err) != CodeValidation {
		t.Fatalf("bad latitude: %v", err)
	}
	if err := r.svc.SetOnboardingLocation(ctx, system.Location{}, "UTC", ""); err != nil {
		t.Fatal(err)
	}
	// 0, 0 and UTC are the defaults, yet the step counts as done.
	if o, _ := r.svc.Onboarding(ctx); !o.LocationSet || o.Completed {
		t.Fatalf("onboarding = %+v", o)
	}
	if err := r.svc.CompleteOnboarding(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.CompleteOnboarding(ctx); CodeOf(err) != CodeOnboardingCompleted {
		t.Fatalf("completing twice: %v", err)
	}

	if _, _, err := r.svc.Login(ctx, "", "x", here); CodeOf(err) != CodeValidation {
		t.Fatalf("empty username: %v", err)
	}
	for range 10 {
		if _, _, err := r.svc.Login(ctx, "ana", "wrong", here); CodeOf(err) != CodeUnauthenticated {
			t.Fatal(err)
		}
	}
	var se *Error
	if _, _, err := r.svc.Login(ctx, "ana", "wrong", here); !errors.As(err, &se) || se.Code != CodeRateLimited || se.RetryAfter != 15*time.Minute {
		t.Fatalf("lockout: %v", err)
	}
	r.svc.Touch(p)
	if err := r.svc.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.svc.Logout(ctx); err != nil {
		t.Fatalf("logging out twice: %v", err)
	}
}

// TestLocationSetBeforeOnboardingExisted: a hub upgraded from 0.5 keeps
// its location and only needs an admin.
func TestLocationSetBeforeOnboardingExisted(t *testing.T) {
	r := start(t)
	withAuth(t, r)
	if _, err := r.svc.UpdateSettings(WithSystem(context.Background()), []byte(`{"location":{"latitude":32,"longitude":34}}`), ""); err != nil {
		t.Fatal(err)
	}
	if o, err := r.svc.Onboarding(context.Background()); err != nil || !o.LocationSet || o.AdminCreated {
		t.Fatalf("onboarding = %+v %v", o, err)
	}
}

func TestWithoutAuth(t *testing.T) {
	r := start(t)
	ctx := WithSystem(context.Background())
	if _, ok := r.svc.AuthenticateSession("x", false); ok {
		t.Fatal("session accepted")
	}
	if _, ok := r.svc.AuthenticateToken("x", false); ok {
		t.Fatal("token accepted")
	}
	r.svc.Touch(Principal{})
	_, _, login := r.svc.Login(ctx, "a", "b", here)
	_, onboarding := r.svc.Onboarding(ctx)
	_, _, first := r.svc.CreateFirstAdmin(ctx, NewUser{}, here)
	_, sessions := r.svc.Sessions(ctx, "")
	_, users := r.svc.Users(ctx)
	_, create := r.svc.CreateUser(ctx, NewUser{})
	_, update := r.svc.UpdateUser(ctx, "x", nil, nil)
	_, tokens := r.svc.Tokens(ctx)
	_, _, token := r.svc.CreateToken(ctx, "x", "", false)
	for what, err := range map[string]error{"login": login, "onboarding": onboarding, "first": first, "sessions": sessions, "users": users,
		"create": create, "update": update, "tokens": tokens, "token": token, "revoke": r.svc.RevokeSession(ctx, "x"),
		"delete": r.svc.DeleteUser(ctx, "x"), "revoke token": r.svc.RevokeToken(ctx, "x"), "password": r.svc.SetPassword(ctx, "x", "", "0123456789", here)} {
		if CodeOf(err) != CodeInternal {
			t.Errorf("%s: %v", what, err)
		}
	}
}

func TestPasswordRules(t *testing.T) {
	for pw, ok := range map[string]bool{"": false, "123456789": false, "1234567890": true, "паролькотик": true,
		strings.Repeat("x", 256): true, strings.Repeat("x", 257): false} {
		if err := checkPassword("/password", pw); (err == nil) != ok {
			t.Errorf("%d characters: %v", len(pw), err)
		}
	}
}

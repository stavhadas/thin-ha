package auth

import (
	"errors"
	"fmt"
	"testing"
	"time"
)

var away = Client{IP: "203.0.113.9", UserAgent: "Phone", Remote: true}

func (r *rig) remoteLogin(name string) (string, Principal) {
	r.t.Helper()
	secret, _, err := r.Login(ctx, name, password, away)
	if err != nil {
		r.t.Fatal(err)
	}
	p, ok := r.Session(secret, true)
	if !ok || !p.Remote {
		r.t.Fatalf("a new remote session must work: %+v", p)
	}
	return secret, p
}

func TestSessionWorksOnlyWhereItStarted(t *testing.T) {
	r := newRig(t)
	lan, _ := r.admin()
	remote, _ := r.remoteLogin("ana")
	for range 2 { // also after a restart
		if _, ok := r.Session(lan, true); ok {
			t.Fatal("a LAN session works remotely")
		}
		if _, ok := r.Session(remote, false); ok {
			t.Fatal("a remote session works on the LAN")
		}
		if _, ok := r.Session(lan, false); !ok {
			t.Fatal("the LAN session has ended")
		}
		if _, ok := r.Session(remote, true); !ok {
			t.Fatal("the remote session has ended")
		}
		r.reload()
	}
}

func TestRemoteSessionIdle(t *testing.T) {
	r := newRig(t)
	lan, u := r.admin()
	remote, _ := r.remoteLogin("ana")
	r.clk.Advance(RemoteSessionIdle - time.Second)
	if _, ok := r.Session(remote, true); !ok {
		t.Fatal("ended too early")
	}
	r.clk.Advance(RemoteSessionIdle)
	if _, ok := r.Session(remote, true); ok {
		t.Fatal("a remote session must end after 7 idle days")
	}
	if _, ok := r.Session(lan, false); !ok {
		t.Fatal("a LAN session lives for 30 idle days")
	}
	if list := r.Sessions(u.ID); len(list) != 1 || list[0].Remote {
		t.Fatalf("sessions = %+v", list)
	}
}

func TestRemoteTokens(t *testing.T) {
	r := newRig(t)
	_, ana := r.admin()
	r.SetRemoteAdmin(true)
	lan, _, err := r.CreateToken(ctx, ana.ID, "lan", false)
	if err != nil {
		t.Fatal(err)
	}
	both, k, err := r.CreateToken(ctx, ana.ID, "both", true)
	if err != nil || !k.RemoteAllowed {
		t.Fatalf("token = %+v %v", k, err)
	}
	for range 2 {
		if _, ok := r.Token(lan, true); ok {
			t.Fatal("a LAN-only token works remotely")
		}
		if _, ok := r.Token(lan, false); !ok {
			t.Fatal("a LAN-only token must work on the LAN")
		}
		for _, remote := range []bool{true, false} {
			if p, ok := r.Token(both, remote); !ok || p.Role != RoleAdmin || p.Remote != remote {
				t.Fatalf("remote %v: %+v %v", remote, p, ok)
			}
		}
		r.reload()
		r.SetRemoteAdmin(true)
	}
}

func TestRemoteAdminOff(t *testing.T) {
	r := newRig(t)
	lan, ana := r.admin()
	r.user("ben", RoleUser)
	tok, _, _ := r.CreateToken(ctx, ana.ID, "x", true)
	// Off until the settings say otherwise.
	if _, u, err := r.Login(ctx, "ana", password, away); err != nil || u.Role != RoleUser {
		t.Fatalf("login = %+v %v", u, err)
	}
	r.SetRemoteAdmin(true)
	secret, p := r.remoteLogin("ana")
	_, ben := r.remoteLogin("ben")
	lanP, _ := r.Session(lan, false)
	tokP, _ := r.Token(tok, true)
	if p.Role != RoleAdmin || tokP.Role != RoleAdmin {
		t.Fatalf("roles = %s %s", p.Role, tokP.Role)
	}
	r.SetRemoteAdmin(true) // no change
	if ended(p) {
		t.Fatal("nothing changed")
	}

	r.SetRemoteAdmin(false)
	if !ended(p) || p.Revoked() || !ended(tokP) {
		t.Fatal("open remote admin connections must come back with the new role")
	}
	if ended(lanP) || ended(ben) {
		t.Fatal("others keep their connection")
	}
	if p, ok := r.Session(secret, true); !ok || p.Role != RoleUser {
		t.Fatalf("session = %+v %v", p, ok)
	}
	if p, ok := r.Token(tok, true); !ok || p.Role != RoleUser {
		t.Fatalf("remote token = %+v %v", p, ok)
	}
	if p, ok := r.Token(tok, false); !ok || p.Role != RoleAdmin {
		t.Fatalf("the same token on the LAN = %+v %v", p, ok)
	}
	if u, _ := r.User(ana.ID); u.Role != RoleAdmin {
		t.Fatal("the stored role must not change")
	}
}

// TestRemoteAccountLockout: guesses from many addresses lock the account
// remotely, and only there.
func TestRemoteAccountLockout(t *testing.T) {
	r := newRig(t)
	r.admin()
	r.user("ben", RoleUser)
	secret, _ := r.remoteLogin("ana")
	from := func(i int) Client { return Client{IP: fmt.Sprintf("198.51.100.%d", i), Remote: true} }
	for i := range maxFailures {
		if _, _, err := r.Login(ctx, "ANA", "wrong", from(i)); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	var locked *LockedError
	if _, _, err := r.Login(ctx, "ana", password, away); !errors.As(err, &locked) || locked.RetryAfter != lockout {
		t.Fatalf("not locked: %v", err)
	}
	if _, ok := r.Session(secret, true); !ok {
		t.Fatal("a session that exists must keep working")
	}
	r.login("ana")       // on the LAN
	r.remoteLogin("ben") // another account
	r.clk.Advance(lockout)
	r.remoteLogin("ana")
}

// TestRemoteTotalLockout: guessing many usernames closes remote logins for
// a while, also for unknown names, and never the LAN's.
func TestRemoteTotalLockout(t *testing.T) {
	r := newRig(t)
	r.admin()
	for i := range maxRemoteFailures {
		c := Client{IP: fmt.Sprintf("198.51.100.%d", i), Remote: true}
		if _, _, err := r.Login(ctx, fmt.Sprintf("user%d", i), "wrong", c); !errors.Is(err, ErrBadCredentials) {
			t.Fatalf("attempt %d: %v", i+1, err)
		}
	}
	var locked *LockedError
	if _, _, err := r.Login(ctx, "ana", password, away); !errors.As(err, &locked) || locked.RetryAfter != remoteLockout {
		t.Fatalf("not closed: %v", err)
	}
	r.login("ana")
	r.clk.Advance(remoteLockout)
	r.remoteLogin("ana")
	r.clk.Advance(failureWindow)
	r.limit.purge()
	if n := len(r.limit.remoteIP.by) + len(r.limit.remoteUser.by) + len(r.limit.remoteTotal.by); n != 0 {
		t.Fatalf("%d keys left", n)
	}
}

// TestRemotePasswordCheck: guessing the current password from a remote
// session counts there, not on the LAN.
func TestRemotePasswordCheck(t *testing.T) {
	r := newRig(t)
	_, ana := r.admin()
	for range maxFailures {
		if err := r.CheckPassword(ctx, ana.ID, "wrong", away); !errors.Is(err, ErrBadCredentials) {
			t.Fatal(err)
		}
	}
	var locked *LockedError
	if err := r.CheckPassword(ctx, ana.ID, password, Client{IP: "198.51.100.1", Remote: true}); !errors.As(err, &locked) {
		t.Fatalf("not locked: %v", err)
	}
	if err := r.CheckPassword(ctx, ana.ID, password, phone); err != nil {
		t.Fatal(err)
	}
}

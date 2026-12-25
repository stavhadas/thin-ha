package remote

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/sim/tailscale"
)

var epoch = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}
func (s *syncBuffer) String() string { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

type rig struct {
	t      *testing.T
	m      *Manager
	fake   *tailscale.Fake
	clk    *clock.Fake
	dir    string
	log    *syncBuffer
	stop   func()
	mu     sync.Mutex
	seen   []Status
	listen error
	open   int // open listeners
}

func newRig(t *testing.T, mode Mode) *rig {
	r := &rig{t: t, fake: tailscale.New(), clk: clock.NewFake(epoch), dir: filepath.Join(t.TempDir(), "tailscale"), log: &syncBuffer{}}
	r.start(mode)
	t.Cleanup(func() { r.stop() })
	return r
}

func (r *rig) start(mode Mode) {
	r.m = New(Options{Clock: r.clk, Logger: slog.New(slog.NewTextHandler(r.log, nil)), Runner: r.fake, Dir: "bin", StateDir: r.dir, Socket: "s.sock",
		Installed: func() bool { return true }, Mode: mode,
		Listen: func(context.Context) (string, func(), error) {
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.listen != nil {
				return "", nil, r.listen
			}
			r.open++
			return "127.0.0.1:8443", func() { r.mu.Lock(); r.open--; r.mu.Unlock() }, nil
		},
		OnChange: func(_ context.Context, st Status) { r.mu.Lock(); r.seen = append(r.seen, st); r.mu.Unlock() }})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := r.m.Run(ctx); err != nil {
			r.t.Error(err)
		}
	}()
	r.stop = sync.OnceFunc(func() { cancel(); <-done })
}

// until advances the clock until ok.
func (r *rig) until(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); { //nolint:forbidigo // real-time wait for the manager's goroutine
		if ok() {
			return
		}
		r.clk.Advance(500 * time.Millisecond)
		time.Sleep(time.Millisecond) //nolint:forbidigo // as above
	}
	r.t.Fatalf("not reached: %s; status %+v, commands %q\n%s", what, r.m.Status(), r.fake.Commands(), r.log)
}

func (r *rig) state(want State) Status {
	r.t.Helper()
	r.until(string(want), func() bool { return r.m.Status().State == want })
	return r.m.Status()
}

// online signs in and publishes the hub.
func (r *rig) online(mode Mode) {
	r.t.Helper()
	r.m.SetMode(mode)
	r.state(StateNeedsLogin)
	r.fake.AllowFunnel(true)
	r.fake.SignIn(epoch.AddDate(0, 0, 180))
	r.state(StateOnline)
}

func TestSetup(t *testing.T) {
	r := newRig(t, ModeOff)
	if st := r.m.Status(); st.State != StateOff || st.SignedIn || !st.Available || r.m.Active() || r.fake.Running() {
		t.Fatalf("at first: %+v", st)
	}
	r.m.SetMode(ModePublic)
	if st := r.state(StateNeedsLogin); st.LoginURL != tailscale.LoginURL || !r.m.Active() {
		t.Fatalf("status = %+v", st)
	}
	r.fake.SignIn(epoch.AddDate(0, 0, 180))
	if st := r.state(StateNeedsApproval); st.ApprovalURL != tailscale.ApprovalURL || st.LoginURL != "" || !st.SignedIn {
		t.Fatalf("status = %+v", st)
	}
	r.fake.AllowFunnel(true)
	st := r.state(StateOnline)
	if st.URL != "https://"+tailscale.Host || r.m.Host() != tailscale.Host || !st.ExpiresAt.Equal(epoch.AddDate(0, 0, 180)) || st.ApprovalURL != "" {
		t.Fatalf("status = %+v", st)
	}
	if mode, target := r.fake.Published(); mode != "public" || target != "http://127.0.0.1:8443" {
		t.Fatalf("published %s to %s", mode, target)
	}

	r.m.SetMode(ModeTailnet)
	r.until("the private mode", func() bool { m, _ := r.fake.Published(); return m == "tailnet" && r.m.Status().State == StateOnline })

	r.m.SetMode(ModeOff)
	r.state(StateOff)
	r.until("tailscaled stopped", func() bool { return !r.fake.Running() && !r.m.Active() })
	r.mu.Lock()
	open := r.open
	r.mu.Unlock()
	if mode, _ := r.fake.Published(); mode != "" || open != 0 || r.m.Host() != "" {
		t.Errorf("still published: %q, %d listeners", mode, open)
	}
	if !r.m.Status().SignedIn || !r.fake.SignedIn() {
		t.Error("turning it off must keep the sign-in")
	}
	r.mu.Lock()
	last := r.seen[len(r.seen)-1]
	r.mu.Unlock()
	if last != r.m.Status() {
		t.Errorf("last reported %+v, status %+v", last, r.m.Status())
	}
	// The links connect the hub to an account: they stay out of the logs.
	if all := r.log.String() + strings.Join(r.m.Logs(), "\n"); strings.Contains(all, "login.tailscale.com") || !strings.Contains(all, "[link removed]") {
		t.Errorf("logs:\n%s", all)
	}
}

func TestLogout(t *testing.T) {
	for name, prepare := range map[string]func(r *rig){
		"while on":  func(*rig) {},
		"while off": func(r *rig) { r.m.SetMode(ModeOff); r.state(StateOff) },
		"offline":   func(r *rig) { r.fake.SetOffline(true) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t, ModeOff)
			r.online(ModePublic)
			prepare(r)
			r.m.Logout()
			r.until("signed out", func() bool { st := r.m.Status(); return st.State == StateOff && !st.SignedIn && !r.fake.Running() })
			if _, err := os.Stat(r.dir); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the state is still there: %v", err)
			}
			if name != "offline" && r.fake.SignedIn() {
				t.Error("Tailscale wasn't told")
			}
		})
	}
}

func TestOutages(t *testing.T) {
	r := newRig(t, ModeOff)
	r.online(ModePublic)

	r.fake.SetOffline(true)
	if st := r.state(StateUnreachable); st.Reason != ReasonNoConnection {
		t.Errorf("status = %+v", st)
	}
	r.fake.SetOffline(false)
	r.state(StateOnline)

	r.fake.Crash()
	r.until("a crash noticed", func() bool { return r.m.Status().Reason == ReasonExited })
	r.state(StateOnline)

	r.fake.AllowFunnel(false)
	r.state(StateNeedsApproval)
	r.fake.AllowFunnel(true)
	r.state(StateOnline)

	r.fake.Expire()
	if st := r.state(StateNeedsLogin); st.SignedIn {
		t.Errorf("status = %+v", st)
	}
	r.fake.SignIn(time.Time{})
	if st := r.state(StateOnline); !st.ExpiresAt.IsZero() {
		t.Errorf("status = %+v", st)
	}

	// A restarted hub goes on by itself.
	r.stop()
	if r.m.Active() || r.fake.Running() {
		t.Error("tailscaled outlived the hub")
	}
	r.start(ModePublic)
	r.state(StateOnline)
}

func TestCannotStart(t *testing.T) {
	r := newRig(t, ModeOff)
	r.mu.Lock()
	r.listen = errors.New("in use")
	r.mu.Unlock()
	r.m.SetMode(ModeTailnet)
	r.until("the port problem", func() bool { return r.m.Status().Reason == ReasonPortInUse })
	r.mu.Lock()
	r.listen = nil
	r.mu.Unlock()
	r.state(StateNeedsLogin)

	r.stop()
	m := New(Options{Clock: r.clk, Dir: t.TempDir(), StateDir: r.dir, Mode: "nonsense"})
	if st := m.Status(); st.Available || st.Mode != ModeOff || !st.SignedIn {
		t.Errorf("status = %+v", st)
	}
	if got := m.session(t.Context()); got != ReasonNotInstalled {
		t.Errorf("reason = %q", got)
	}
}

func TestTailscaleURL(t *testing.T) {
	for _, u := range []string{"", "http://login.tailscale.com/a/1", "https://evil.example/a", "javascript:alert(1)", "https://login.tailscale.com.evil.example/a"} {
		if tailscaleURL(u) != "" {
			t.Errorf("%q accepted", u)
		}
	}
}

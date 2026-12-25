// Package tailscale is a fake of the tailscaled and tailscale programs, for
// tests and the simulator: signing in, allowing Funnel, publishing, and
// outages, modelled on what docs/spikes/S-7.md recorded. Nothing is reachable
// from outside.
package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/supervisor"
)

// The links the fake gives out, and the hub's name.
const (
	LoginURL    = "https://login.tailscale.com/a/fake0login"
	ApprovalURL = "https://login.tailscale.com/f/funnel?node=fake0node"
	Host        = "home.example.ts.net"
)

var errStopped = errors.New("tailscaled is not running")

// Fake stands in for both programs. It is a supervisor.Runner.
type Fake struct {
	// Auto signs in and allows Funnel by itself, after a few status calls.
	Auto bool

	mu        sync.Mutex
	changed   chan struct{} // closed and replaced on every change
	running   bool
	crash     context.CancelFunc
	signedIn  bool
	loginOpen bool // `up` is waiting
	allowed   bool
	offline   bool
	expiry    time.Time
	published string // "public", "tailnet" or ""
	target    string
	calls     int
	commands  []string
}

// New returns a fake that is not signed in, with Funnel not allowed.
func New() *Fake { return &Fake{changed: make(chan struct{})} }

func (f *Fake) set(change func()) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change()
	close(f.changed)
	f.changed = make(chan struct{})
}

// SignIn is the user opening the sign-in link; expiry is when the sign-in
// ends, zero for never.
func (f *Fake) SignIn(expiry time.Time) { f.set(func() { f.signedIn, f.expiry = true, expiry }) }

// Expire ends the sign-in.
func (f *Fake) Expire() { f.set(func() { f.signedIn = false }) }

// AllowFunnel is the user allowing Funnel, or taking it back.
func (f *Fake) AllowFunnel(on bool) { f.set(func() { f.allowed = on }) }

// SetOffline cuts the connection to Tailscale, or restores it.
func (f *Fake) SetOffline(on bool) { f.set(func() { f.offline = on }) }

// Crash ends tailscaled.
func (f *Fake) Crash() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.crash != nil {
		f.crash()
	}
}

// Running reports whether tailscaled runs.
func (f *Fake) Running() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.running }

// SignedIn reports whether the hub is signed in.
func (f *Fake) SignedIn() bool { f.mu.Lock(); defer f.mu.Unlock(); return f.signedIn }

// Published returns who can reach the hub ("public", "tailnet" or "") and
// where requests go.
func (f *Fake) Published() (mode, target string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.published, f.target
}

// Commands returns the commands so far except status, without the socket.
func (f *Fake) Commands() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.commands...)
}

type process struct {
	done chan struct{}
	err  error
}

func (p *process) Wait() error { <-p.done; return p.err }

// Start runs one of the two programs.
func (f *Fake) Start(ctx context.Context, s supervisor.Spec) (supervisor.Process, error) {
	run := f.command
	if filepath.Base(s.Path) == "tailscaled" {
		run = f.daemon
	}
	out := s.Output
	if out == nil {
		out = io.Discard
	}
	p := &process{done: make(chan struct{})}
	go func() {
		defer close(p.done)
		p.err = run(ctx, s.Args, out)
	}()
	return p, nil
}

func (f *Fake) daemon(ctx context.Context, args []string, out io.Writer) error {
	for _, a := range args {
		if dir, ok := strings.CutPrefix(a, "--statedir="); ok {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "tailscaled.state"), []byte("{}"), 0o600); err != nil {
				return err
			}
		}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.set(func() { f.running, f.crash = true, cancel })
	_, _ = fmt.Fprintf(out, "fake tailscaled started\nAuthURL is %s\n", LoginURL)
	<-ctx.Done()
	f.set(func() { f.running, f.crash, f.loginOpen = false, nil, false })
	return errors.New("signal: terminated")
}

// wait blocks until ok, which is called with the lock held.
func (f *Fake) wait(ctx context.Context, ok func() bool) error {
	for {
		f.mu.Lock()
		running, done, changed := f.running, ok(), f.changed
		f.mu.Unlock()
		switch {
		case !running:
			return errStopped
		case done:
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-changed:
		}
	}
}

func (f *Fake) command(ctx context.Context, args []string, out io.Writer) error {
	if len(args) > 0 && strings.HasPrefix(args[0], "--socket=") {
		args = args[1:]
	}
	line := strings.Join(args, " ")
	if line == "status --json" {
		return f.status(out)
	}
	f.mu.Lock()
	f.commands = append(f.commands, line)
	running, allowed := f.running, f.allowed
	f.mu.Unlock()
	if !running {
		return errStopped
	}
	publish := func(mode string) { f.set(func() { f.published, f.target = mode, args[len(args)-1] }) }
	switch {
	case args[0] == "up":
		f.set(func() { f.loginOpen = true })
		_, _ = fmt.Fprintf(out, "\nTo authenticate, visit:\n\n\t%s\n\n", LoginURL)
		err := f.wait(ctx, func() bool { return f.signedIn })
		f.set(func() { f.loginOpen = false })
		return err
	case line == "funnel reset", line == "serve reset":
		f.set(func() { f.published, f.target = "", "" })
	case args[0] == "funnel":
		if !allowed {
			_, _ = fmt.Fprintf(out, "\nFunnel is not enabled on your tailnet.\nTo enable, visit:\n\n         %s\n\n", ApprovalURL)
			if err := f.wait(ctx, func() bool { return f.allowed }); err != nil {
				return err
			}
		}
		publish("public")
	case args[0] == "serve":
		publish("tailnet")
	case line == "logout":
		f.mu.Lock()
		offline := f.offline
		f.mu.Unlock()
		if offline {
			return errors.New("no connection")
		}
		f.set(func() { f.signedIn = false })
	default:
		return fmt.Errorf("unknown command %q", line)
	}
	return nil
}

func (f *Fake) status(out io.Writer) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.running {
		return errStopped
	}
	if f.Auto {
		f.calls++
		if f.calls%3 == 0 && (f.loginOpen || f.signedIn && !f.allowed) {
			f.allowed, f.signedIn = f.signedIn, true
			close(f.changed)
			f.changed = make(chan struct{})
		}
	}
	self := map[string]any{"DNSName": Host + ".", "Online": f.signedIn && !f.offline, "CapMap": map[string]any{}}
	st := map[string]any{"BackendState": "Running", "AuthURL": "", "Self": self}
	if !f.signedIn {
		st["BackendState"] = "NeedsLogin"
		self["DNSName"] = ""
		if f.loginOpen {
			st["AuthURL"] = LoginURL
		}
	}
	if f.allowed {
		self["CapMap"] = map[string]any{"https": nil, "funnel": nil}
	}
	if !f.expiry.IsZero() {
		self["KeyExpiry"] = f.expiry
	}
	return json.NewEncoder(out).Encode(st)
}

// Package remote runs remote access (FR-73): it starts tailscaled as a child
// process while remote access is on, signs it in, publishes the hub through
// Tailscale Funnel or to the user's tailnet only, and reports how that goes
// (decisions 0015 and 0017). It is the only package that knows Tailscale.
package remote

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/supervisor"
)

// Mode is who can reach the hub from outside.
type Mode string

// Modes.
const (
	ModeOff     Mode = "off"
	ModePublic  Mode = "public"  // everyone with the address, through Funnel
	ModeTailnet Mode = "tailnet" // only devices signed in to the user's tailnet
)

// Valid reports whether m is a mode.
func (m Mode) Valid() bool { return m == ModeOff || m == ModePublic || m == ModeTailnet }

// State is how remote access is doing.
type State string

// States.
const (
	StateOff           State = "off"
	StateStarting      State = "starting"
	StateNeedsLogin    State = "needs_login"
	StateNeedsApproval State = "needs_funnel_approval"
	StateOnline        State = "online"
	StateUnreachable   State = "unreachable"
)

// Reasons for StateUnreachable.
const (
	ReasonNotInstalled = "not_installed"
	ReasonPortInUse    = "port_in_use"
	ReasonExited       = "tailscale_exited"
	ReasonNoAnswer     = "tailscale_not_answering"
	ReasonSetupFailed  = "tailscale_setup_failed"
	ReasonNoConnection = "no_connection"
)

// Status describes remote access. The links let whoever opens them connect
// the hub to a Tailscale account, so they are for admins and never logged.
type Status struct {
	Available   bool // Tailscale is installed
	Mode        Mode
	State       State
	Reason      string    // with StateUnreachable
	URL         string    // the hub's address, once known
	LoginURL    string    // with StateNeedsLogin; "" until Tailscale gives one
	ApprovalURL string    // with StateNeedsApproval; "" if unknown
	SignedIn    bool      // the hub holds a Tailscale sign-in
	ExpiresAt   time.Time // when the sign-in ends; zero: never, or unknown
}

const (
	hostname   = "home" // public, so it doesn't say thin-HA (decision 0017)
	logLines   = 500
	startGrace = time.Minute // how long connecting may take before it counts as unreachable
	// offDelay lets the answer to a remote "turn off" reach the client.
	offDelay    = time.Second
	cmdTimeout  = 15 * time.Second
	pollFast    = time.Second      // while something is about to change
	pollSlow    = 30 * time.Second // else: each poll starts a process
	fastFor     = 10 * time.Minute // how long after a change to poll fast
	retrySetup  = 15 * time.Second
	stateFile   = "tailscaled.state"
	daemonName  = "tailscaled"
	cliName     = "tailscale"
	errorOutput = 300 // bytes of a failed command's output to log
)

// Options configures a Manager.
type Options struct {
	Clock  clock.Clock
	Logger *slog.Logger
	Runner supervisor.Runner // default supervisor.ExecRunner

	Dir      string // holds tailscaled and tailscale
	StateDir string // tailscaled's own directory
	Socket   string // tailscaled's control socket
	// Installed overrides the check that Dir holds the programs.
	Installed func() bool

	// Listen opens the remote listener and returns its address. It is open
	// only while remote access is on.
	Listen func(ctx context.Context) (addr string, stop func(), err error)
	// OnChange is called with every new status, one at a time, and once a
	// day with the same one, so that dates in it are looked at again.
	OnChange func(ctx context.Context, st Status)
	// Mode is the mode to start with.
	Mode Mode
}

// Manager runs remote access. It is safe for concurrent use.
type Manager struct {
	opts Options
	logs *supervisor.Ring
	wake chan struct{}

	mu     sync.Mutex
	mode   Mode
	logout bool
	active bool // tailscaled may be running
	st     Status
	told   Status // the last one OnChange got
	toldAt time.Time
	since  time.Time // of the last real change
}

// New returns a manager. Run starts it.
func New(opts Options) *Manager {
	if opts.Runner == nil {
		opts.Runner = supervisor.ExecRunner{}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.OnChange == nil {
		opts.OnChange = func(context.Context, Status) {}
	}
	if opts.Installed == nil {
		opts.Installed = func() bool {
			_, err := os.Stat(filepath.Join(opts.Dir, daemonName))
			return err == nil
		}
	}
	if !opts.Mode.Valid() {
		opts.Mode = ModeOff
	}
	m := &Manager{opts: opts, logs: supervisor.NewRing(logLines), wake: make(chan struct{}, 1), mode: opts.Mode}
	_, err := os.Stat(filepath.Join(opts.StateDir, stateFile))
	m.st = Status{Mode: m.mode, State: StateOff, SignedIn: err == nil, Available: opts.Installed()}
	if m.mode != ModeOff {
		m.st.State = StateStarting
	}
	m.told, m.toldAt, m.since = m.st, opts.Clock.Now(), opts.Clock.Now()
	return m
}

// Status returns how remote access is doing.
func (m *Manager) Status() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.st
}

// Host returns the hub's public host name, "" while it isn't known.
func (m *Manager) Host() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return hostOf(m.st.URL)
}

// Active reports whether tailscaled may be running, so whether loopback
// connections may come from other devices (decision 0017). It is true from
// before tailscaled starts until after it has ended.
func (m *Manager) Active() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// Logs returns tailscaled's recent output, without sign-in links.
func (m *Manager) Logs() []string { return m.logs.Lines() }

// SetMode changes the mode. The status follows.
func (m *Manager) SetMode(mode Mode) Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mode != mode {
		m.mode, m.st.Mode = mode, mode
		if mode != ModeOff {
			m.st.State, m.st.Reason, m.st.ApprovalURL = StateStarting, "", ""
		}
		m.poke()
	}
	return m.st
}

// Logout turns remote access off, signs the hub out of Tailscale and
// forgets the sign-in. The status follows.
func (m *Manager) Logout() Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.mode, m.st.Mode, m.logout = ModeOff, ModeOff, true
	m.poke()
	return m.st
}

func (m *Manager) poke() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) want() (Mode, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mode, m.logout
}

// update changes the status and reports it if it is different.
func (m *Manager) update(ctx context.Context, change func(*Status)) {
	m.mu.Lock()
	now := m.opts.Clock.Now()
	before, daily := m.told, now.Sub(m.toldAt) >= 24*time.Hour
	change(&m.st)
	m.st.Mode = m.mode
	after := m.st
	m.told = after
	if after == before && !daily {
		m.mu.Unlock()
		return
	}
	m.toldAt = now
	if after != before {
		m.since = now
	}
	m.mu.Unlock()
	if after.State != before.State || after.Reason != before.Reason {
		m.opts.Logger.Info("remote access changed", "state", string(after.State), "reason", after.Reason, "mode", string(after.Mode))
	}
	m.opts.OnChange(ctx, after)
}

// pace slows polling down when nothing has changed for a while, such as
// during a long outage.
func (m *Manager) pace(wait time.Duration) time.Duration {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.opts.Clock.Now().Sub(m.since) > fastFor {
		return max(wait, pollSlow)
	}
	return wait
}

// setState sets the state; the links belong to one state each.
func setState(s State, reason string) func(*Status) {
	return func(st *Status) { st.State, st.Reason, st.LoginURL, st.ApprovalURL = s, reason, "", "" }
}

// Run keeps remote access as it should be until ctx is cancelled, then
// stops tailscaled.
func (m *Manager) Run(ctx context.Context) error {
	var bo supervisor.Backoff
	for ctx.Err() == nil {
		mode, logout := m.want()
		if mode == ModeOff && !logout {
			m.update(ctx, func(st *Status) { setState(StateOff, "")(st); st.URL = "" })
			select {
			case <-ctx.Done():
			case <-m.wake:
			}
			continue
		}
		started := m.opts.Clock.Now()
		reason := m.session(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if reason == "" { // it ended because it should
			bo = supervisor.Backoff{}
			continue
		}
		if logout {
			// Tailscale can't be told; at least the hub forgets the sign-in.
			m.forget(ctx)
			continue
		}
		wait, _ := bo.Next(m.opts.Clock.Now(), m.opts.Clock.Now().Sub(started))
		m.opts.Logger.Warn("remote access not running, retrying", "reason", reason, "retry_in", wait.String())
		m.update(ctx, setState(StateUnreachable, reason))
		select {
		case <-ctx.Done():
		case <-m.wake:
		case <-m.opts.Clock.After(wait):
		}
	}
	return nil
}

// forget removes the sign-in from the hub. tailscaled must not be running.
func (m *Manager) forget(ctx context.Context) {
	if err := os.RemoveAll(m.opts.StateDir); err != nil {
		m.opts.Logger.Error("tailscale sign-in not removed", "err", err)
	}
	m.mu.Lock()
	m.logout = false
	m.mu.Unlock()
	m.update(ctx, func(st *Status) { st.SignedIn, st.URL, st.ExpiresAt = false, "", time.Time{} })
}

func (m *Manager) setActive(on bool) {
	m.mu.Lock()
	m.active = on
	m.mu.Unlock()
}

// session runs tailscaled once. It returns "" when remote access was turned
// off or signed out, else why it ended.
func (m *Manager) session(ctx context.Context) (reason string) {
	if !m.opts.Installed() {
		return ReasonNotInstalled
	}
	m.update(ctx, setState(StateStarting, ""))
	addr, stopListener, err := m.opts.Listen(ctx)
	if err != nil {
		m.opts.Logger.Warn("remote listener not opened", "err", err)
		return ReasonPortInUse
	}
	defer stopListener()

	m.setActive(true)
	defer m.setActive(false)
	dctx, stop := context.WithCancel(ctx)
	out := &logWriter{ring: m.logs}
	p, err := m.opts.Runner.Start(dctx, supervisor.Spec{Path: filepath.Join(m.opts.Dir, daemonName),
		Args: []string{"--tun=userspace-networking", "--no-logs-no-support", "--statedir=" + m.opts.StateDir, "--socket=" + m.opts.Socket, "--port=0"},
		Env:  childEnv(), Output: out})
	if err != nil {
		stop()
		m.opts.Logger.Warn("tailscaled start failed", "err", err)
		return ReasonExited
	}
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		if err := p.Wait(); err != nil && dctx.Err() == nil {
			m.opts.Logger.Warn("tailscaled exited", "err", err)
		}
	}()
	d := &driver{m: m, target: "http://" + addr, started: m.opts.Clock.Now()}
	signedOut := false
	defer func() {
		d.stop()
		stop()
		<-exited
		if signedOut {
			m.forget(ctx)
		}
	}()

	for {
		mode, logout := m.want()
		if logout || mode == ModeOff {
			select { // see offDelay
			case <-ctx.Done():
				return ""
			case <-m.opts.Clock.After(offDelay):
			}
			d.leave(dctx, logout)
			signedOut = logout
			return ""
		}
		wait := m.pace(d.step(dctx, mode))
		select {
		case <-ctx.Done():
			return ""
		case <-exited:
			return ReasonExited
		case <-m.wake:
		case <-m.opts.Clock.After(wait):
		}
	}
}

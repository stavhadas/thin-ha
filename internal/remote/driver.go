package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/supervisor"
)

// tsStatus is the part of `tailscale status --json` in use (spike S-7).
type tsStatus struct {
	BackendState string
	AuthURL      string
	Self         struct {
		DNSName   string
		Online    bool
		KeyExpiry *time.Time
		CapMap    map[string]json.RawMessage
	}
}

const machinesURL = "https://login.tailscale.com/admin/machines"

// driver steers one running tailscaled through the tailscale CLI. Only the
// manager's goroutine uses it.
type driver struct {
	m       *Manager
	target  string // the remote listener
	started time.Time

	up      *job      // signing in; runs until the user has opened the link
	apply   *job      // publishing; runs until the user has allowed Funnel
	applyTo Mode      // what apply publishes
	applied Mode      // what is published, "" if not known
	upAt    time.Time // when to try signing in again
	pubAt   time.Time // when to try publishing again
	failed  bool      // the last attempt to publish failed
	wasUp   bool      // connected since tailscaled started
	hadCap  bool      // Funnel was allowed since tailscaled started
}

// step looks at tailscaled, does what is next, and returns when to look again.
func (d *driver) step(ctx context.Context, mode Mode) time.Duration {
	now := d.m.opts.Clock.Now()
	early := now.Sub(d.started) < startGrace && !d.wasUp
	st, err := d.status(ctx)
	if err != nil {
		if ctx.Err() != nil || early {
			return pollFast // its socket isn't there yet
		}
		d.m.update(ctx, setState(StateUnreachable, ReasonNoAnswer))
		return pollFast
	}
	switch st.BackendState {
	case "NeedsLogin", "Stopped":
		d.applied = "" // another account may sign in
		d.endApply()
		if d.up.finished() && !now.Before(d.upAt) {
			if d.up != nil {
				d.up.logFailure(d.m, "sign-in failed")
			}
			d.upAt = now.Add(retrySetup)
			d.up = d.start(ctx, []string{"up", "--hostname=" + hostname, "--accept-dns=false"})
		}
		link := tailscaleURL(st.AuthURL)
		if st.BackendState == "NeedsLogin" && (link != "" || !early) {
			d.m.update(ctx, func(s *Status) {
				setState(StateNeedsLogin, "")(s)
				s.SignedIn, s.LoginURL, s.URL, s.ExpiresAt = false, link, "", time.Time{}
			})
		}
		return pollFast
	case "NeedsMachineAuth": // the tailnet's admin approves new devices
		d.m.update(ctx, func(s *Status) { setState(StateNeedsApproval, "")(s); s.SignedIn, s.ApprovalURL = true, machinesURL })
		return pollFast
	case "Running":
		return d.running(ctx, mode, st, early)
	}
	return pollFast // starting
}

// running handles a tailscaled that is signed in.
func (d *driver) running(ctx context.Context, mode Mode, st tsStatus, early bool) time.Duration {
	now := d.m.opts.Clock.Now()
	common := func(s *Status) {
		s.SignedIn, s.URL, s.ExpiresAt = true, "", time.Time{}
		if name := strings.TrimSuffix(st.Self.DNSName, "."); name != "" {
			s.URL = "https://" + strings.ToLower(name)
		}
		if st.Self.KeyExpiry != nil {
			s.ExpiresAt = st.Self.KeyExpiry.UTC()
		}
	}
	set := func(state State, reason string) {
		d.m.update(ctx, func(s *Status) { setState(state, reason)(s); common(s) })
	}
	d.wasUp = d.wasUp || st.Self.Online

	// Funnel can be taken back in the Tailscale console.
	_, funnel := st.Self.CapMap["funnel"]
	if mode == ModePublic && d.applied == mode && d.hadCap && !funnel {
		d.applied = ""
	}
	d.hadCap = funnel

	if d.applied != mode {
		if d.applyTo != mode {
			d.endApply()
			d.pubAt = time.Time{}
		}
		switch {
		case d.apply == nil && !now.Before(d.pubAt):
			d.applyTo, d.apply = mode, d.start(ctx, d.publish(mode)...)
		case d.apply != nil && d.apply.finished():
			if d.apply.err == nil {
				d.applied, d.failed = mode, false
			} else {
				d.apply.logFailure(d.m, "publishing the hub failed")
				d.pubAt, d.failed = now.Add(retrySetup), true
			}
			d.apply = nil
		}
	}
	if d.applied != mode {
		link := ""
		if d.apply != nil {
			link = d.apply.link()
		}
		switch {
		case link != "":
			d.m.update(ctx, func(s *Status) { setState(StateNeedsApproval, "")(s); common(s); s.ApprovalURL = link })
		case d.failed:
			set(StateUnreachable, ReasonSetupFailed)
		default:
			set(StateStarting, "")
		}
		return pollFast
	}
	switch {
	case st.Self.Online:
		set(StateOnline, "")
		return pollSlow
	case early:
		set(StateStarting, "")
	default:
		set(StateUnreachable, ReasonNoConnection)
	}
	return pollFast
}

// publish returns the commands that publish the remote listener for mode.
// tailscaled keeps the result across restarts, so a private hub first makes
// sure that it isn't public any more.
func (d *driver) publish(mode Mode) [][]string {
	if mode == ModePublic {
		return [][]string{{"funnel", "--bg", "--yes", "--https=443", d.target}}
	}
	return [][]string{{"funnel", "reset"}, {"serve", "--bg", "--yes", "--https=443", d.target}}
}

// leave takes the hub offline before tailscaled stops, so it doesn't come
// back by itself at the next start, and signs out if asked to.
func (d *driver) leave(ctx context.Context, logout bool) {
	d.stop()
	if logout { // tailscaled may have been started just for this
		for i := 0; i < int(cmdTimeout/time.Second) && ctx.Err() == nil; i++ {
			if _, err := d.status(ctx); err == nil {
				break
			}
			<-d.m.opts.Clock.After(time.Second)
		}
	}
	cmds := [][]string{{"funnel", "reset"}}
	if logout {
		cmds = append(cmds, []string{"logout"})
	}
	for _, c := range cmds {
		j := d.start(ctx, c)
		select {
		case <-j.done:
		case <-d.m.opts.Clock.After(cmdTimeout):
			j.cancel()
			<-j.done
		}
		j.logFailure(d.m, "tailscale command failed")
	}
}

// stop ends the commands that are still running.
func (d *driver) stop() {
	d.endApply()
	if d.up != nil {
		d.up.cancel()
		<-d.up.done
		d.up = nil
	}
}

func (d *driver) endApply() {
	if d.apply != nil {
		d.apply.cancel()
		<-d.apply.done
		d.apply, d.failed = nil, false
	}
}

func (d *driver) status(ctx context.Context) (tsStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, cmdTimeout)
	defer cancel()
	j := d.start(ctx, []string{"status", "--json"})
	<-j.done
	var st tsStatus
	out := j.out.bytes()
	i := bytes.IndexByte(out, '{')
	if i < 0 {
		return st, errors.Join(errors.New("tailscale status: no answer"), j.err)
	}
	err := json.NewDecoder(bytes.NewReader(out[i:])).Decode(&st)
	return st, err
}

// job is a running series of CLI commands.
type job struct {
	name   string
	cancel context.CancelFunc
	done   chan struct{}
	err    error // valid once done is closed
	out    output
}

// start runs commands one after the other, until one fails.
func (d *driver) start(ctx context.Context, cmds ...[]string) *job {
	ctx, cancel := context.WithCancel(ctx)
	j := &job{name: cmds[0][0], cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(j.done)
		defer cancel()
		for _, args := range cmds {
			p, err := d.m.opts.Runner.Start(ctx, supervisor.Spec{Path: filepath.Join(d.m.opts.Dir, cliName),
				Args: append([]string{"--socket=" + d.m.opts.Socket}, args...), Env: childEnv(), Output: &j.out})
			if err == nil {
				err = p.Wait()
			}
			if err != nil {
				j.err = err
				return
			}
		}
	}()
	return j
}

// finished reports whether the job has ended, or was never started.
func (j *job) finished() bool {
	if j == nil {
		return true
	}
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

func (j *job) logFailure(m *Manager, what string) {
	if j.finished() && j.err != nil {
		out := redact(strings.TrimSpace(string(j.out.bytes())))
		if len(out) > errorOutput {
			out = out[:errorOutput]
		}
		m.opts.Logger.Warn("tailscale command failed", "command", j.name, "what", what, "err", j.err, "output", out)
	}
}

// link returns the Tailscale page the command asks the user to open.
func (j *job) link() string { return tailscaleURL(string(linkRe.Find(j.out.bytes()))) }

// output collects what a command prints, up to a limit.
type output struct {
	mu  sync.Mutex
	buf []byte
}

const maxOutput = 4 << 20 // a status with a large tailnet

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if room := maxOutput - len(o.buf); room > 0 {
		o.buf = append(o.buf, p[:min(len(p), room)]...)
	}
	return len(p), nil
}

func (o *output) bytes() []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	return bytes.Clone(o.buf)
}

// linkRe matches the links of Tailscale's website that connect a device or
// allow something: secrets, as far as logs are concerned.
var linkRe = regexp.MustCompile(`https://login\.tailscale\.com/[^\s"'<>]*`)

func redact(s string) string { return linkRe.ReplaceAllString(s, "[link removed]") }

// tailscaleURL returns u if it leads to Tailscale's sign-in site: the UI
// shows it as a link.
func tailscaleURL(u string) string {
	if p, err := url.Parse(u); err != nil || p.Scheme != "https" || p.Host != "login.tailscale.com" {
		return ""
	}
	return u
}

func hostOf(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return ""
	}
	return p.Hostname()
}

// childEnv is the core's environment without systemd's notification socket,
// which tailscaled would use too.
func childEnv() []string {
	var out []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "NOTIFY_SOCKET=") && !strings.HasPrefix(e, "WATCHDOG_") {
			out = append(out, e)
		}
	}
	return out
}

// logWriter keeps tailscaled's output lines, without sign-in links.
type logWriter struct {
	ring *supervisor.Ring
	mu   sync.Mutex
	buf  []byte
}

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.ring.Add(redact(string(w.buf[:i])))
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 64<<10 { // a runaway line
		w.ring.Add(redact(string(w.buf)))
		w.buf = nil
	}
	return len(p), nil
}

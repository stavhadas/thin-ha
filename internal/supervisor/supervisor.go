// Package supervisor runs Zigbee2MQTT as a child process (arch §3.2, §5.3,
// §8.7): it detects the coordinator, writes Z2M's configuration before every
// start, spawns Node, keeps Z2M's output in a RAM ring (G-07), and restarts
// it with backoff when it exits.
package supervisor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
)

// Reasons reported with the adapter status while Z2M isn't running.
const (
	ReasonStarting        = "z2m_starting"
	ReasonNoCoordinator   = "coordinator_not_found"
	ReasonNotInstalled    = "z2m_not_installed"
	ReasonExited          = "z2m_exited"
	ReasonFirmwareTooOld  = "coordinator_firmware_too_old"
	ReasonTooManyFailures = "z2m_restarting_repeatedly"
	reasonRestart         = "restart" // Restart was called; not a failure
	DefaultSerialDir      = "/dev/serial/by-id"
	configName            = "configuration.yaml"
	degradedAfter         = 5
	degradedWindow        = 10 * time.Minute
	degradedRetry         = 60 * time.Second
	stableAfter           = time.Minute
	logRingLines          = 1000
	stopGrace             = 10 * time.Second
)

// backoff is the restart delay after consecutive failures (arch §8.7).
var backoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// firmwareTooOld matches Z2M's refusal of old EmberZNet firmware (decision 0004).
var firmwareTooOld = regexp.MustCompile(`Adapter EZSP protocol version \(\d+\) is not supported`)

// Spec is a process to start.
type Spec struct {
	Path   string
	Args   []string
	Dir    string
	Env    []string
	Output io.Writer // stdout and stderr
}

// Process is a started process.
type Process interface {
	// Wait blocks until the process exits.
	Wait() error
}

// Runner starts processes. Cancelling ctx stops the process.
type Runner interface {
	Start(ctx context.Context, s Spec) (Process, error)
}

// Options configures a Supervisor.
type Options struct {
	Settings Settings
	Clock    clock.Clock
	Logger   *slog.Logger
	Runner   Runner // default ExecRunner

	Node      string // path to the node binary
	Z2MDir    string // directory holding Z2M's index.js
	DataDir   string // ZIGBEE2MQTT_DATA; configuration.yaml is written here
	SerialDir string // default DefaultSerialDir
	Port      string // override coordinator detection
	Adapter   string // override the adapter type

	BaseTopic   string
	MQTTServer  string
	Credentials Credentials

	// Status reports why Z2M isn't running (nil: it is; the bridge decides).
	Status func(*adapter.Status)
}

// Supervisor keeps Z2M running.
type Supervisor struct {
	opts Options
	logs *Ring

	mu          sync.Mutex
	coordinator Coordinator
	stop        context.CancelFunc // stops the running Z2M
	restarting  bool
}

// Restart stops Z2M so that it starts again at once with a freshly
// written configuration (e.g. after the availability settings changed).
// It is not counted as a failure.
func (s *Supervisor) Restart() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop != nil {
		s.restarting = true
		s.stop()
	}
}

// New returns a supervisor. Run starts it.
func New(opts Options) *Supervisor {
	if opts.Runner == nil {
		opts.Runner = ExecRunner{}
	}
	if opts.Logger == nil {
		opts.Logger = slog.New(slog.DiscardHandler)
	}
	if opts.SerialDir == "" {
		opts.SerialDir = DefaultSerialDir
	}
	if opts.Status == nil {
		opts.Status = func(*adapter.Status) {}
	}
	return &Supervisor{opts: opts, logs: NewRing(logRingLines)}
}

// Logs returns Z2M's recent output lines.
func (s *Supervisor) Logs() []string { return s.logs.Lines() }

// Coordinator returns the coordinator used for the last start.
func (s *Supervisor) Coordinator() Coordinator {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.coordinator
}

func (s *Supervisor) status(state, reason string) {
	s.opts.Status(&adapter.Status{State: state, Reason: reason, Coordinator: adapter.Coordinator{Port: s.Coordinator().Port}})
}

// Run keeps Z2M running until ctx is cancelled, then stops it.
func (s *Supervisor) Run(ctx context.Context) error {
	var failures []time.Time
	consecutive := 0
	for {
		reason, ran, err := s.runOnce(ctx)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		if reason == reasonRestart {
			s.opts.Logger.Info("z2m restarting")
			continue
		}
		now := s.opts.Clock.Now()
		if ran >= stableAfter {
			consecutive = 0
		}
		failures = append(recent(failures, now), now)
		wait := backoff[min(consecutive, len(backoff)-1)]
		consecutive++
		state := adapter.StatusDown
		if len(failures) >= degradedAfter {
			state, wait = adapter.StatusDegraded, degradedRetry
			if reason == ReasonExited {
				reason = ReasonTooManyFailures
			}
		}
		s.status(state, reason)
		s.opts.Logger.Warn("z2m not running, retrying", "reason", reason, "retry_in", wait.String())
		select {
		case <-ctx.Done():
			return nil
		case <-s.opts.Clock.After(wait):
		}
	}
}

func recent(ts []time.Time, now time.Time) []time.Time {
	out := ts[:0]
	for _, t := range ts {
		if now.Sub(t) < degradedWindow {
			out = append(out, t)
		}
	}
	return out
}

// runOnce starts Z2M and waits for it to exit. It returns why Z2M isn't
// running and how long it ran. err is set only for problems retrying can't fix.
func (s *Supervisor) runOnce(ctx context.Context) (reason string, ran time.Duration, err error) {
	if _, err := os.Stat(filepath.Join(s.opts.Z2MDir, "index.js")); err != nil {
		return ReasonNotInstalled, 0, nil
	}
	c, ok := Detect(s.opts.SerialDir, s.opts.Port, s.opts.Adapter)
	if !ok {
		return ReasonNoCoordinator, 0, nil
	}
	s.mu.Lock()
	s.coordinator = c
	s.mu.Unlock()

	network, err := EnsureNetwork(ctx, s.opts.Settings)
	if err != nil {
		return "", 0, err
	}
	avail, err := LoadAvailability(ctx, s.opts.Settings)
	if err != nil {
		return "", 0, err
	}
	cfg, err := Z2MConfig{BaseTopic: s.opts.BaseTopic, MQTTServer: s.opts.MQTTServer, Credentials: s.opts.Credentials,
		Coordinator: c, Network: network, Availability: avail}.Render()
	if err != nil {
		return "", 0, err
	}
	if err := os.MkdirAll(s.opts.DataDir, 0o750); err != nil {
		return "", 0, fmt.Errorf("supervisor: %w", err)
	}
	// Written before every start; Z2M's own edits are not used (arch §5.3).
	if err := os.WriteFile(filepath.Join(s.opts.DataDir, configName), cfg, 0o600); err != nil {
		return "", 0, fmt.Errorf("supervisor: %w", err)
	}

	s.status(adapter.StatusStarting, ReasonStarting)
	watch := &watcher{ring: s.logs}
	started := s.opts.Clock.Now()
	pctx, stop := context.WithCancel(ctx)
	defer stop()
	s.mu.Lock()
	s.stop, s.restarting = stop, false
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.stop = nil
		s.mu.Unlock()
	}()
	p, err := s.opts.Runner.Start(pctx, Spec{
		Path: s.opts.Node, Args: []string{"index.js"}, Dir: s.opts.Z2MDir,
		Env:    append(os.Environ(), "ZIGBEE2MQTT_DATA="+s.opts.DataDir),
		Output: watch,
	})
	if err != nil {
		s.opts.Logger.Warn("z2m start failed", "err", err)
		return ReasonExited, 0, nil
	}
	s.opts.Logger.Info("z2m started", "port", c.Port, "adapter", c.Adapter)
	waitErr := p.Wait()
	ran = s.opts.Clock.Now().Sub(started)
	if ctx.Err() != nil {
		return "", ran, nil
	}
	s.mu.Lock()
	restarting := s.restarting
	s.mu.Unlock()
	if restarting {
		return reasonRestart, ran, nil
	}
	s.opts.Logger.Warn("z2m exited", "err", fmt.Sprint(waitErr), "ran", ran.String())
	if watch.firmwareTooOld() {
		return ReasonFirmwareTooOld, ran, nil
	}
	return ReasonExited, ran, nil
}

// watcher splits Z2M's output into lines for the ring and looks for known
// fatal messages.
type watcher struct {
	ring *Ring
	mu   sync.Mutex
	buf  []byte
	old  bool
}

func (w *watcher) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := indexByte(w.buf, '\n')
		if i < 0 {
			break
		}
		w.line(string(w.buf[:i]))
		w.buf = w.buf[i+1:]
	}
	if len(w.buf) > 64<<10 { // a runaway line: keep what we have
		w.line(string(w.buf))
		w.buf = nil
	}
	return len(p), nil
}

func (w *watcher) line(l string) {
	w.ring.Add(l)
	if firmwareTooOld.MatchString(l) {
		w.old = true
	}
}

func (w *watcher) firmwareTooOld() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.old
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}

// Ring keeps the last n lines in RAM.
type Ring struct {
	mu    sync.Mutex
	lines []string
	next  int
	full  bool
}

// NewRing returns a ring of n lines.
func NewRing(n int) *Ring { return &Ring{lines: make([]string, n)} }

// Add appends a line, dropping the oldest when full.
func (r *Ring) Add(l string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines[r.next] = l
	r.next = (r.next + 1) % len(r.lines)
	r.full = r.full || r.next == 0
}

// Lines returns the lines, oldest first.
func (r *Ring) Lines() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.full {
		return append([]string(nil), r.lines[:r.next]...)
	}
	return append(append([]string(nil), r.lines[r.next:]...), r.lines[:r.next]...)
}

// ExecRunner starts real processes. On Linux the child gets SIGTERM if the
// core dies (Pdeathsig, arch §3.2); cancelling ctx sends SIGTERM and kills
// it after a grace period.
type ExecRunner struct{}

// Start starts s.
func (ExecRunner) Start(ctx context.Context, s Spec) (Process, error) {
	cmd := exec.CommandContext(ctx, s.Path, s.Args...) //nolint:gosec // the node path comes from the core's own flags
	cmd.Dir, cmd.Env, cmd.Stdout, cmd.Stderr = s.Dir, s.Env, s.Output, s.Output
	cmd.Cancel = func() error { return terminate(cmd.Process) }
	cmd.WaitDelay = stopGrace
	setPdeathsig(cmd)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("supervisor: %w", err)
	}
	return cmd, nil
}

var errNoProcess = errors.New("no process")

package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/clock"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type memSettings struct {
	mu   sync.Mutex
	m    map[string]json.RawMessage
	fail bool
}

func (s *memSettings) Setting(_ context.Context, k string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail {
		return nil, false, errors.New("db down")
	}
	v, ok := s.m[k]
	return v, ok, nil
}

func (s *memSettings) PutSetting(_ context.Context, k string, v json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[k] = v
	return nil
}

func newSettings() *memSettings { return &memSettings{m: map[string]json.RawMessage{}} }

func TestEnsureIdentity(t *testing.T) {
	ctx := context.Background()
	s := newSettings()
	n, err := EnsureNetwork(ctx, s)
	if err != nil || len(n.Key) != 16 || len(n.ExtPanID) != 8 || n.PanID < 1 || n.PanID > 0xFFF0 || n.Channel != DefaultChannel {
		t.Fatalf("network = %+v, %v", n, err)
	}
	again, _ := EnsureNetwork(ctx, s)
	if again.PanID != n.PanID || again.Key[0] != n.Key[0] {
		t.Fatal("network regenerated")
	}
	c, err := EnsureCredentials(ctx, s)
	if err != nil || c.Username != "z2m" || len(c.Password) != 48 {
		t.Fatalf("credentials = %+v, %v", c, err)
	}
	if again, _ := EnsureCredentials(ctx, s); again != c {
		t.Fatal("credentials regenerated")
	}
	s.m[KeyNetwork] = json.RawMessage(`"x"`)
	if _, err := EnsureNetwork(ctx, s); err == nil {
		t.Fatal("bad setting accepted")
	}
	s.fail = true
	if _, err := EnsureCredentials(ctx, s); err == nil {
		t.Fatal("db error hidden")
	}
}

func TestDetect(t *testing.T) {
	dir := t.TempDir()
	if _, ok := Detect(dir, "", ""); ok {
		t.Fatal("found a stick in an empty dir")
	}
	for _, n := range []string{"usb-Some_Mouse-if00", "usb-ITead_Sonoff_Zigbee_3.0_USB_Dongle_Plus_V2_c8a-if00-port0"} {
		if err := os.WriteFile(filepath.Join(dir, n), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	c, ok := Detect(dir, "", "")
	if !ok || c.Adapter != "ember" || !strings.HasSuffix(c.Port, "Dongle_Plus_V2_c8a-if00-port0") {
		t.Fatalf("detect = %+v %v", c, ok)
	}
	if c, _ := Detect(dir, "", "zstack"); c.Adapter != "zstack" {
		t.Fatalf("override adapter = %+v", c)
	}
	mouse := filepath.Join(dir, "usb-Some_Mouse-if00")
	if _, ok := Detect(dir, mouse, ""); ok {
		t.Fatal("unknown stick without adapter type")
	}
	if c, ok := Detect(dir, mouse, "deconz"); !ok || c.Port != mouse {
		t.Fatalf("explicit port = %+v", c)
	}
	if _, ok := Detect(dir, filepath.Join(dir, "missing"), "ember"); ok {
		t.Fatal("missing port accepted")
	}
}

func TestRender(t *testing.T) {
	b, err := Z2MConfig{BaseTopic: "thinha/z2m", MQTTServer: "mqtt://127.0.0.1:1883", Credentials: Credentials{"z2m", "pw"},
		Coordinator: Coordinator{"/dev/serial/by-id/x", "ember"}, Network: Network{Key: []int{1}, PanID: 7, ExtPanID: []int{2}, Channel: 15}}.Render()
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Frontend struct{ Enabled bool }
		MQTT     struct{ BaseTopic, User, Password string } `json:"mqtt"`
		Serial   struct {
			Adapter  string
			Baudrate int
		}
		Advanced map[string]any
		OTA      map[string]bool `json:"ota"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Frontend.Enabled || cfg.MQTT.User != "z2m" || cfg.Serial.Baudrate != 115200 || cfg.Advanced["cache_state_persistent"] != false ||
		cfg.Advanced["channel"] != 15.0 || !cfg.OTA["disable_automatic_update_check"] {
		t.Fatalf("config = %s", b)
	}
	if m, bt := timeouts(t, b); m != 10 || bt != 1500 {
		t.Fatalf("default availability %d/%d: %s", m, bt, b)
	}
}

// timeouts returns the active (minutes) and passive (both in minutes, as Z2M wants)
// availability timeouts of a rendered config.
func timeouts(t *testing.T, b []byte) (active, passive int) {
	t.Helper()
	var cfg struct {
		Availability struct {
			Enabled bool
			Active  struct{ Timeout int }
			Passive struct{ Timeout int }
		}
	}
	if err := json.Unmarshal(b, &cfg); err != nil || !cfg.Availability.Enabled {
		t.Fatalf("config %s: %v", b, err)
	}
	return cfg.Availability.Active.Timeout, cfg.Availability.Passive.Timeout
}

func TestLoadAvailability(t *testing.T) {
	ctx := context.Background()
	s := newSettings()
	if a, err := LoadAvailability(ctx, s); err != nil || a != DefaultAvailability {
		t.Fatalf("empty = %+v, %v", a, err)
	}
	s.m[KeyZigbee] = json.RawMessage(`{"availability":{"mains_timeout_min":3,"battery_timeout_h":0}}`)
	if a, err := LoadAvailability(ctx, s); err != nil || a != (Availability{3, 25}) {
		t.Fatalf("partial = %+v, %v", a, err)
	}
	s.m[KeyZigbee] = json.RawMessage(`"x"`)
	if _, err := LoadAvailability(ctx, s); err == nil {
		t.Fatal("bad settings accepted")
	}
}

func TestRestart(t *testing.T) {
	r := start(t, true, true)
	r.proc(t)
	r.status.wait(t, adapter.StatusStarting, ReasonStarting)
	r.settings.mu.Lock()
	r.settings.m[KeyZigbee] = json.RawMessage(`{"availability":{"mains_timeout_min":2,"battery_timeout_h":1}}`)
	r.settings.mu.Unlock()
	r.sup.Restart()
	r.proc(t) // started again without a backoff
	b, err := os.ReadFile(filepath.Join(r.data, configName))
	if err != nil {
		t.Fatal(err)
	}
	if m, bt := timeouts(t, b); m != 2 || bt != 60 {
		t.Fatalf("availability %d/%d: %s", m, bt, b)
	}
	r.status.mu.Lock()
	list := append([]*adapter.Status(nil), r.status.list...)
	r.status.mu.Unlock()
	for _, st := range list {
		if st.State == adapter.StatusDown {
			t.Fatalf("restart reported as %+v", st)
		}
	}
	r.sup.Restart() // while running again: still fine
	r.proc(t)
}

func TestRing(t *testing.T) {
	r := NewRing(3)
	if len(r.Lines()) != 0 {
		t.Fatal("not empty")
	}
	for _, l := range []string{"a", "b", "c", "d"} {
		r.Add(l)
	}
	if got := strings.Join(r.Lines(), ""); got != "bcd" {
		t.Fatalf("lines = %q", got)
	}
	w := &watcher{ring: NewRing(10)}
	_, _ = w.Write([]byte("one\ntw"))
	_, _ = w.Write([]byte("o\n" + strings.Repeat("x", 70<<10)))
	if got := w.ring.Lines(); len(got) != 3 || got[1] != "two" {
		t.Fatalf("watcher lines = %d", len(got))
	}
}

// fakeRunner hands out processes the test ends.
type fakeRunner struct {
	mu     sync.Mutex
	starts []Spec
	procs  chan *fakeProc
	fail   bool
}

type fakeProc struct {
	done chan error
}

func (p *fakeProc) Wait() error { return <-p.done }

func (r *fakeRunner) Start(ctx context.Context, s Spec) (Process, error) {
	r.mu.Lock()
	r.starts = append(r.starts, s)
	fail := r.fail
	r.mu.Unlock()
	if fail {
		return nil, errors.New("exec failed")
	}
	p := &fakeProc{done: make(chan error, 1)}
	go func() {
		<-ctx.Done()
		p.done <- ctx.Err()
	}()
	r.procs <- p
	return p, nil
}

type statusLog struct {
	mu   sync.Mutex
	list []*adapter.Status
	c    chan struct{}
}

func (l *statusLog) add(s *adapter.Status) {
	l.mu.Lock()
	l.list = append(l.list, s)
	l.mu.Unlock()
	l.c <- struct{}{}
}

func (l *statusLog) last() *adapter.Status {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.list[len(l.list)-1]
}

func (l *statusLog) wait(t *testing.T, state, reason string) {
	t.Helper()
	timeout := time.After(3 * time.Second)
	for {
		select {
		case <-l.c:
			if s := l.last(); s != nil && s.State == state && s.Reason == reason {
				return
			}
		case <-timeout:
			t.Fatalf("no status %s/%s; last %+v", state, reason, l.last())
		}
	}
}

type rig struct {
	sup      *Supervisor
	settings *memSettings
	clk      *clock.Fake
	runner   *fakeRunner
	status   *statusLog
	data     string
	serial   string
	z2m      string
	cancel   context.CancelFunc
	done     chan error
	once     sync.Once
}

func start(t *testing.T, withStick, installed bool) *rig {
	t.Helper()
	r := &rig{clk: clock.NewFake(time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)), runner: &fakeRunner{procs: make(chan *fakeProc, 16)},
		status: &statusLog{c: make(chan struct{}, 256)}, data: filepath.Join(t.TempDir(), "z2m"), serial: t.TempDir(), z2m: t.TempDir()}
	if withStick {
		if err := os.WriteFile(filepath.Join(r.serial, "usb-Itead_Sonoff_Zigbee_3.0_USB_Dongle_Plus_V2-if00-port0"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if installed {
		if err := os.WriteFile(filepath.Join(r.z2m, "index.js"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	r.settings = newSettings()
	r.sup = New(Options{Settings: r.settings, Clock: r.clk, Runner: r.runner, Node: "node", Z2MDir: r.z2m, DataDir: r.data,
		SerialDir: r.serial, BaseTopic: "thinha/z2m", MQTTServer: "mqtt://127.0.0.1:1883", Credentials: Credentials{"z2m", "pw"},
		Status: r.status.add})
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel, r.done = cancel, make(chan error, 1)
	go func() { r.done <- r.sup.Run(ctx) }()
	t.Cleanup(r.stop)
	return r
}

func (r *rig) stop() {
	r.once.Do(func() {
		r.cancel()
		if err := <-r.done; err != nil {
			panic(err)
		}
	})
}

// advance moves the clock once a timer is pending.
func (r *rig) advance(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for r.clk.Pending() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no timer pending")
		}
		runtime.Gosched()
		time.Sleep(time.Millisecond)
	}
	r.clk.Advance(d)
}

func (r *rig) proc(t *testing.T) *fakeProc {
	t.Helper()
	select {
	case p := <-r.runner.procs:
		return p
	case <-time.After(3 * time.Second):
		t.Fatal("z2m not started")
		return nil
	}
}

func TestStartRestartAndDegrade(t *testing.T) {
	r := start(t, true, true)
	p := r.proc(t)
	r.status.wait(t, adapter.StatusStarting, ReasonStarting)

	b, err := os.ReadFile(filepath.Join(r.data, configName))
	if err != nil || !strings.Contains(string(b), `"adapter": "ember"`) || !strings.Contains(string(b), `"password": "pw"`) {
		t.Fatalf("config = %s, %v", b, err)
	}
	r.runner.mu.Lock()
	spec := r.runner.starts[0]
	r.runner.mu.Unlock()
	if spec.Path != "node" || spec.Dir != r.z2m || spec.Env[len(spec.Env)-1] != "ZIGBEE2MQTT_DATA="+r.data {
		t.Fatalf("spec = %+v", spec)
	}
	if !strings.HasSuffix(r.sup.Coordinator().Port, "Dongle_Plus_V2-if00-port0") {
		t.Fatalf("coordinator = %+v", r.sup.Coordinator())
	}

	// Firmware too old: recognised from the output.
	_, _ = spec.Output.Write([]byte("error: Adapter EZSP protocol version (8) is not supported by Host [13-19]\n"))
	p.done <- errors.New("exit status 1")
	r.status.wait(t, adapter.StatusDown, ReasonFirmwareTooOld)
	if logs := r.sup.Logs(); len(logs) != 1 {
		t.Fatalf("logs = %v", logs)
	}

	// Backoff 2, 4, 8, 15 s; the fifth failure in 10 min degrades.
	for i, d := range []time.Duration{2, 4, 8, 15} {
		r.advance(t, d*time.Second)
		p = r.proc(t)
		r.status.wait(t, adapter.StatusStarting, ReasonStarting)
		p.done <- errors.New("crash")
		if i < 3 {
			r.status.wait(t, adapter.StatusDown, ReasonExited)
		}
	}
	r.status.wait(t, adapter.StatusDegraded, ReasonTooManyFailures)
	r.advance(t, degradedRetry)
	r.proc(t)
}

func TestNoCoordinatorAndNotInstalled(t *testing.T) {
	r := start(t, false, true)
	r.status.wait(t, adapter.StatusDown, ReasonNoCoordinator)
	r.stop()

	r = start(t, true, false)
	r.status.wait(t, adapter.StatusDown, ReasonNotInstalled)
}

func TestStartFailureAndStableReset(t *testing.T) {
	r := start(t, true, true)
	p := r.proc(t)
	r.clk.Advance(2 * time.Minute) // ran long enough to count as stable
	r.runner.mu.Lock()
	r.runner.fail = true
	r.runner.mu.Unlock()
	p.done <- errors.New("crash")
	r.status.wait(t, adapter.StatusDown, ReasonExited)
	r.advance(t, 2*time.Second) // first backoff again
	r.status.wait(t, adapter.StatusDown, ReasonExited)
}

func TestSettingsErrorStops(t *testing.T) {
	s := newSettings()
	s.fail = true
	dir, serial := t.TempDir(), t.TempDir()
	_ = os.WriteFile(filepath.Join(dir, "index.js"), nil, 0o600)
	_ = os.WriteFile(filepath.Join(serial, "usb-ZBDongle-E-if00"), nil, 0o600)
	sup := New(Options{Settings: s, Clock: clock.NewFake(time.Now()), Z2MDir: dir, SerialDir: serial, DataDir: t.TempDir()})
	if err := sup.Run(context.Background()); err == nil {
		t.Fatal("settings error hidden")
	}
}

func TestExecRunner(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs a POSIX shell")
	}
	var out strings.Builder
	p, err := ExecRunner{}.Start(context.Background(), Spec{Path: "/bin/sh", Args: []string{"-c", "echo hi"}, Output: &syncWriter{w: &out}})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Wait(); err != nil || out.String() != "hi\n" {
		t.Fatalf("wait = %v, out %q", err, out.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	p, err = ExecRunner{}.Start(ctx, Spec{Path: "/bin/sh", Args: []string{"-c", "sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := p.Wait(); err == nil {
		t.Fatal("cancelled process exited cleanly")
	}
	if _, err := (ExecRunner{}).Start(context.Background(), Spec{Path: "/nonexistent"}); err == nil {
		t.Fatal("missing binary started")
	}
	if terminate(nil) == nil {
		t.Fatal("nil process")
	}
}

type syncWriter struct {
	mu sync.Mutex
	w  *strings.Builder
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

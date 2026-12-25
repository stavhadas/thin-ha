// Package testkit starts a whole core in-process for integration tests
// (testing.md §4): the store in a temp dir, the embedded broker on a random
// port, the Zigbee2MQTT simulator, the Z2M adapter, the service, the HTTP
// API on an httptest server and a fake clock. It is wired like
// cmd/thin-ha, minus the supervisor (the simulator stands in for Z2M).
//
// Requests are sent as the admin "admin" unless a test says otherwise.
// Every response read through Do is validated against api/openapi.yaml
// (CT-4).
package testkit

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stavhadas/thin-ha/internal/adapter"
	"github.com/stavhadas/thin-ha/internal/adapter/sensibo"
	"github.com/stavhadas/thin-ha/internal/adapter/yeelight"
	"github.com/stavhadas/thin-ha/internal/adapter/z2m"
	"github.com/stavhadas/thin-ha/internal/auth"
	"github.com/stavhadas/thin-ha/internal/automation"
	"github.com/stavhadas/thin-ha/internal/broker"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/history"
	"github.com/stavhadas/thin-ha/internal/httpapi"
	"github.com/stavhadas/thin-ha/internal/link"
	"github.com/stavhadas/thin-ha/internal/registry"
	"github.com/stavhadas/thin-ha/internal/remote"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/internal/system"
	"github.com/stavhadas/thin-ha/migrations"
	"github.com/stavhadas/thin-ha/sim"
	sensibosim "github.com/stavhadas/thin-ha/sim/sensibo"
	tailscalesim "github.com/stavhadas/thin-ha/sim/tailscale"
	yeesim "github.com/stavhadas/thin-ha/sim/yeelight"
)

// Epoch is where the kit's fake clock starts.
var Epoch = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

// Scenario is the built-in scenario Start simulates.
const Scenario = "scenarios/one-light.json"

// Message is one MQTT message seen by Messages.
type Message struct {
	Topic   string
	Payload []byte
}

// SensiboKey is the API key the fake Sensibo API accepts.
const SensiboKey = "kit-sensibo-key"

// Password is the password of the kit's admin, whose username is "admin".
const Password = "testkit password"

// cheapHash keeps logins fast in tests.
var cheapHash = auth.Params{Time: 1, MemoryKiB: 64, Threads: 1}

// Kit is one running core. All of it is stopped by t.Cleanup.
type Kit struct {
	t       testing.TB
	URL     string
	Clock   *clock.Fake
	Broker  *broker.Broker
	Sim     *sim.Sim
	Adapter *z2m.Adapter
	// Yeelight is the Yeelight adapter, and Yeelights the scenario's fake
	// Yeelights by id; both are nil when the scenario has none.
	Yeelight  *yeelight.Adapter
	Yeelights map[string]*yeesim.Device
	// Sensibo is the Sensibo adapter, started without an API key, and
	// SensiboAPI the fake API holding the scenario's pods (key SensiboKey);
	// both are nil when the scenario has none.
	Sensibo    *sensibo.Adapter
	SensiboAPI *sensibosim.Server
	Service    *service.Service
	API        *httpapi.Server
	History    *history.Recorder
	// Automations is the engine; Traces receives every run's trace (it
	// drops traces when nobody reads them).
	Automations *automation.Engine
	Traces      chan automation.Trace

	// Cookie is the admin's session cookie, sent with every request; ""
	// before onboarding (StartFresh).
	Cookie string
	// Auth manages the users, sessions and tokens.
	Auth *auth.Manager
	// Certs holds the HTTPS certificate. The kit itself serves plain HTTP.
	Certs *system.Certs

	settingsMu      sync.Mutex
	settingsChanged []string

	contract *Contract
	subID    atomic.Int64

	// RemoteURL is the remote listener (FR-67), which RemoteDo uses. Unlike
	// on a hub, it is always open.
	RemoteURL string
	// Remote runs remote access, with Tailscale as the fake of its programs.
	Remote    *remote.Manager
	Tailscale *tailscalesim.Fake
}

// subscribedBus tells when the adapter has subscribed.
type subscribedBus struct {
	*broker.Broker
	once sync.Once
	done chan struct{}
}

func (b *subscribedBus) Subscribe(filter string, id int, h func(topic string, payload []byte)) error {
	err := b.Broker.Subscribe(filter, id, h)
	b.once.Do(func() { close(b.done) })
	return err
}

// Start starts a core with the built-in one-light scenario.
func Start(t testing.TB) *Kit {
	t.Helper()
	return StartScenario(t, Scenario)
}

// StartScenario starts a core simulating a built-in scenario.
func StartScenario(t testing.TB, scenario string) *Kit {
	t.Helper()
	k := StartFresh(t, scenario)
	secret, u, err := k.Auth.CreateFirstAdmin(context.Background(), auth.NewUser{Username: "admin", Password: Password}, auth.Client{IP: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	k.Cookie = secret
	if err := k.Service.CompleteOnboarding(service.WithPrincipal(context.Background(), service.Principal{UserID: u.ID, Role: u.Role})); err != nil {
		t.Fatal(err)
	}
	return k
}

// StartFresh is StartScenario without the admin: a new hub, before
// onboarding.
func StartFresh(t testing.TB, scenario string) *Kit {
	t.Helper()
	k := &Kit{t: t, Clock: clock.NewFake(Epoch)}
	c, err := LoadContract()
	if err != nil {
		t.Fatal(err)
	}
	k.contract = c

	ctx, cancel := context.WithCancel(context.Background())
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "thin-ha.db"), migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	reg, err := registry.Open(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	b, err := broker.Start(ctx, broker.Options{Addr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	k.Broker = b

	sc, err := sim.Load(sim.Builtin, scenario)
	if err != nil {
		t.Fatal(err)
	}
	k.Sim = sim.New(b, k.Clock, sc, nil)
	adapterBus := &subscribedBus{Broker: b, done: make(chan struct{})}
	k.Adapter = z2m.New(z2m.Options{Bus: adapterBus, Clock: k.Clock})
	var settings *system.Manager
	settings = system.NewManager(db, func(section string) {
		k.settingsMu.Lock()
		k.settingsChanged = append(k.settingsChanged, section)
		k.settingsMu.Unlock()
		if section == "remote" {
			k.loadRemote(settings)
		}
	})
	var more []adapter.Adapter
	if len(sc.Yeelights) > 0 {
		k.Yeelights = map[string]*yeesim.Device{}
		var devs []*yeesim.Device
		for _, y := range sc.Yeelights {
			d := yeesim.NewDevice(y.ID, y.Model)
			if err := d.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(d.Stop)
			k.Yeelights[y.ID] = d
			devs = append(devs, d)
		}
		resp, err := yeesim.NewResponder(devs...)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(resp.Close)
		k.Yeelight = yeelight.New(yeelight.Options{Clock: k.Clock, SearchAddrs: []string{resp.Addr()}, ListenAddr: "-"})
		more = append(more, k.Yeelight)
	}
	if len(sc.Sensibos) > 0 {
		k.SensiboAPI = sensibosim.NewServer(SensiboKey)
		for _, p := range sc.Sensibos {
			k.SensiboAPI.Add(sensibosim.NewPod(p.ID, p.Room))
		}
		if err := k.SensiboAPI.Start(ctx); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(k.SensiboAPI.Stop)
		k.Sensibo = sensibo.New(sensibo.Options{Clock: k.Clock, BaseURL: k.SensiboAPI.BaseURL()})
		more = append(more, k.Sensibo)
	}
	if k.Auth, err = auth.New(ctx, auth.Options{Store: db, Clock: k.Clock, Params: cheapHash}); err != nil {
		t.Fatal(err)
	}
	k.loadRemote(settings)
	if k.Certs, err = system.NewCerts(system.CertOptions{Files: store.NewFiles(filepath.Join(t.TempDir(), "tls")), Clock: k.Clock}); err != nil {
		t.Fatal(err)
	}
	states := state.New(k.Clock, state.NewBus())
	k.Tailscale = tailscalesim.New()
	k.Remote = remote.New(remote.Options{Clock: k.Clock, Runner: k.Tailscale, StateDir: filepath.Join(t.TempDir(), "tailscale"),
		Installed: func() bool { return true },
		Listen: func(context.Context) (string, func(), error) {
			return strings.TrimPrefix(k.RemoteURL, "http://"), func() {}, nil
		},
		OnChange: func(ctx context.Context, st remote.Status) { k.Service.RemoteChanged(ctx, st) }})
	k.Service = service.New(service.Options{Registry: reg, States: states, Adapter: k.Adapter, Adapters: more, Clock: k.Clock,
		Settings: settings, History: db, DB: db, Auth: k.Auth, Certs: k.Certs, Remote: k.Remote, FlushHistory: func(ctx context.Context) { k.History.Flush(ctx) }})
	if err := k.Service.Load(ctx); err != nil {
		t.Fatal(err)
	}
	k.History = history.New(history.Options{Store: db, States: states, Entity: reg.Entity, Clock: k.Clock,
		RetentionDays: func(ctx context.Context) (int, error) {
			st, err := settings.Get(ctx)
			return st.History.RetentionDays, err
		}})

	var wg sync.WaitGroup
	run := func(name string, f func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := f(ctx); err != nil {
				t.Errorf("testkit: %s: %v", name, err)
			}
		}()
	}
	// As in production, where Z2M starts long after the adapter: the
	// simulator's first messages aren't retained and would be lost.
	run("adapter", k.Adapter.Run)
	<-adapterBus.done
	run("sim", k.Sim.Run)
	if k.Yeelight != nil {
		run("yeelight", k.Yeelight.Run)
	}
	if k.Sensibo != nil {
		run("sensibo", k.Sensibo.Run)
	}
	run("service", k.Service.Run)
	run("history", k.History.Run)
	run("link", link.New(link.Options{Service: k.Service, Clock: k.Clock}).Run)
	k.Traces = make(chan automation.Trace, 1000)
	k.Automations = automation.New(automation.Options{Service: k.Service, Timers: db, Clock: k.Clock,
		OnTrace: func(tr automation.Trace) {
			select {
			case k.Traces <- tr:
			default:
			}
		}})
	run("automation", k.Automations.Run)

	k.API = httpapi.New(httpapi.Options{Clock: k.Clock, Started: k.Clock.Now(), Service: k.Service})
	srv := httptest.NewServer(k.API)
	k.URL = srv.URL
	away := httptest.NewServer(httpapi.Remote(k.API, func() string { return RemoteHost }))
	k.RemoteURL = away.URL
	run("remote", k.Remote.Run)
	t.Cleanup(func() {
		away.Close()
		srv.Close()
		cancel()
		wg.Wait()
		if err := b.Close(); err != nil {
			t.Error(err)
		}
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return k
}

func (k *Kit) loadRemote(settings *system.Manager) {
	st, err := settings.Get(context.Background())
	if err != nil {
		k.t.Errorf("testkit: %v", err)
		return
	}
	k.Auth.SetRemoteAdmin(st.Remote.AllowAdmin)
}

// Get requests path from the core and returns the status code and body.
func (k *Kit) Get(path string) (int, []byte) {
	k.t.Helper()
	return k.Do(http.MethodGet, path, "")
}

// Do sends a request with an optional JSON body and validates the response
// against api/openapi.yaml (CT-4).
func (k *Kit) Do(method, path, body string) (int, []byte) {
	k.t.Helper()
	code, out, _ := k.DoWith(method, path, body, nil)
	return code, out
}

// SessionCookie is the session cookie's name over plain HTTP, which the
// kit serves.
const SessionCookie = "thinha_session_http"

// Anonymous are the DoWith headers of a request without a login.
var Anonymous = map[string]string{"Cookie": "", "Origin": ""}

// DoWith is Do with extra request headers, where "" removes one the kit
// sends by itself; it also returns the response headers.
func (k *Kit) DoWith(method, path, body string, header map[string]string) (int, []byte, http.Header) {
	k.t.Helper()
	return k.do(method, k.URL, path, body, map[string]string{"Cookie": SessionCookie + "=" + k.Cookie, "Origin": k.URL}, header)
}

// RemoteHost is the hub's public name in the kit, and RemoteCookie the name
// of the session cookie there.
const (
	RemoteHost   = tailscalesim.Host
	RemoteCookie = "thinha_session"
)

// RemoteDo sends a request through the remote listener, as tailscaled passes
// it on, with the session cookie secret ("" sends none).
func (k *Kit) RemoteDo(method, path, body, secret string, header map[string]string) (int, []byte, http.Header) {
	k.t.Helper()
	base := map[string]string{"Host": RemoteHost, "Origin": "https://" + RemoteHost, "X-Forwarded-For": "203.0.113.9"}
	if secret != "" {
		base["Cookie"] = RemoteCookie + "=" + secret
	}
	return k.do(method, k.RemoteURL, path, body, base, header)
}

func (k *Kit) do(method, url, path, body string, base, header map[string]string) (int, []byte, http.Header) {
	k.t.Helper()
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, url+path, rd)
	if err != nil {
		k.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, h := range []map[string]string{base, header} {
		for name, v := range h {
			switch {
			case v == "":
				req.Header.Del(name)
			case name == "Host":
				req.Host = v
			default:
				req.Header.Set(name, v)
			}
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	if err != nil {
		k.t.Fatal(err)
	}
	if resp.StatusCode == http.StatusMisdirectedRequest {
		return resp.StatusCode, out, resp.Header // from the remote listener, not the API
	}
	if err := k.contract.Validate(method, path, resp.StatusCode, resp.Header.Get("Content-Type"), out); err != nil {
		k.t.Errorf("%v\nbody: %s", err, out)
	}
	if err := CheckErrorCode(resp.Header.Get("Content-Type"), out); err != nil {
		k.t.Error(err)
	}
	return resp.StatusCode, out, resp.Header
}

// JSON is Do that decodes the response into v.
func (k *Kit) JSON(method, path, body string, v any) int {
	k.t.Helper()
	code, out := k.Do(method, path, body)
	if err := json.Unmarshal(out, v); err != nil {
		k.t.Fatalf("%s %s: %v: %s", method, path, err, out)
	}
	return code
}

// SettingsChanged returns the settings sections changed so far, in order
// (where cmd/thin-ha restarts Z2M for "zigbee").
func (k *Kit) SettingsChanged() []string {
	k.settingsMu.Lock()
	defer k.settingsMu.Unlock()
	return append([]string(nil), k.settingsChanged...)
}

// FlushHistory writes the recorder's pending rows until cond holds (the
// recorder takes events from the bus on its own goroutine).
func (k *Kit) FlushHistory(what string, cond func() bool) {
	k.t.Helper()
	k.Eventually(what, func() bool {
		k.History.Flush(context.Background())
		return cond()
	})
}

// Contract returns the CT-4 validator.
func (k *Kit) Contract() *Contract { return k.contract }

// CreateAutomation saves an automation through the API, waits until the
// engine has loaded it and returns its ID.
func (k *Kit) CreateAutomation(doc string) string {
	k.t.Helper()
	var rec struct{ ID string }
	if code := k.JSON(http.MethodPost, "/api/v1/automations", doc, &rec); code != http.StatusCreated {
		k.t.Fatalf("testkit: creating an automation: %d", code)
	}
	k.Eventually("automation loaded", func() bool { return k.Automations.Has(rec.ID) })
	return rec.ID
}

// Trace returns the next automation trace.
func (k *Kit) Trace() automation.Trace {
	k.t.Helper()
	select {
	case tr := <-k.Traces:
		return tr
	case <-time.After(5 * time.Second):
		k.t.Fatal("testkit: no automation trace")
	}
	return automation.Trace{}
}

// Eventually polls cond (real time) until it holds.
func (k *Kit) Eventually(what string, cond func() bool) {
	k.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			k.t.Fatalf("testkit: timed out waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// Ready waits until the adapter is ready and the registry has n entities.
func (k *Kit) Ready(n int) {
	k.t.Helper()
	k.Eventually("adapter ready", func() bool {
		return k.Adapter.Status().State == adapter.StatusReady && len(k.Service.Entities(service.EntityFilter{IncludeHidden: true})) >= n
	})
}

// WaitState waits until an entity's state is want and returns it.
func (k *Kit) WaitState(entityID string, want any) service.Entity {
	k.t.Helper()
	var e service.Entity
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		e, ok = k.Service.Entity(entityID)
		if ok && e.State == want {
			return e
		}
		if time.Now().After(deadline) {
			k.t.Fatalf("testkit: %s = %s (available %v, known %v), want %s", entityID, toString(e.State), e.Available, ok, toString(want))
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func toString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// PairDevice opens permit-join through the API and moves the fake clock
// until the device ieee has joined and been interviewed, as in the
// pairing-demo scenario. It returns the device's registry status.
func (k *Kit) PairDevice(ieee string) string {
	k.t.Helper()
	if code, body := k.Do(http.MethodPost, "/api/v1/zigbee/permit_join", `{"seconds":60}`); code != http.StatusOK {
		k.t.Fatalf("permit_join = %d %s", code, body)
	}
	var status string
	k.Eventually("device "+ieee+" interviewed", func() bool {
		if d, ok := k.Service.Device(ieee); ok && d.Status != registry.StatusInterviewing {
			status = d.Status
			return true
		}
		k.Clock.Advance(time.Second)
		return false
	})
	return status
}

// Messages subscribes to filter until the test ends. Retained messages come first.
func (k *Kit) Messages(filter string) <-chan Message {
	k.t.Helper()
	ch := make(chan Message, 256)
	id := int(k.subID.Add(1)) + 1000
	err := k.Broker.Subscribe(filter, id, func(topic string, payload []byte) {
		select {
		case ch <- Message{Topic: topic, Payload: append([]byte(nil), payload...)}:
		default:
			k.t.Errorf("testkit: message buffer for %q is full", filter)
		}
	})
	if err != nil {
		k.t.Fatal(err)
	}
	k.t.Cleanup(func() { _ = k.Broker.Unsubscribe(filter, id) })
	return ch
}

// Next returns the next message from ch, failing the test after timeout.
func (k *Kit) Next(ch <-chan Message, timeout time.Duration) Message {
	k.t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case m := <-ch:
		return m
	case <-timer.C:
		k.t.Fatalf("testkit: no message within %s", timeout)
		return Message{}
	}
}

// WaitTopic returns the first message on topic (a retained one if present).
func (k *Kit) WaitTopic(topic string, timeout time.Duration) []byte {
	k.t.Helper()
	return k.Next(k.Messages(topic), timeout).Payload
}

// Publish sends a message as an MQTT client would.
func (k *Kit) Publish(topic, payload string) {
	k.t.Helper()
	if err := k.Broker.Publish(topic, []byte(payload), false); err != nil {
		k.t.Fatal(err)
	}
}

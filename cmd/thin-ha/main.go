// Command thin-ha is the thin-HA core: one static binary that serves the UI
// and API, runs the automation engine and supervises Zigbee2MQTT
// (stack.md §2.1). This file wires the components and handles subcommands;
// it is the only place components are wired.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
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
	"github.com/stavhadas/thin-ha/internal/scheduler"
	"github.com/stavhadas/thin-ha/internal/service"
	"github.com/stavhadas/thin-ha/internal/state"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/internal/supervisor"
	"github.com/stavhadas/thin-ha/internal/system"
	"github.com/stavhadas/thin-ha/internal/version"
	"github.com/stavhadas/thin-ha/internal/web"
	"github.com/stavhadas/thin-ha/migrations"
	"github.com/stavhadas/thin-ha/sim"
	sensibosim "github.com/stavhadas/thin-ha/sim/sensibo"
	tailscalesim "github.com/stavhadas/thin-ha/sim/tailscale"
	yeesim "github.com/stavhadas/thin-ha/sim/yeelight"
)

const usage = `Usage: thin-ha <command> [flags]

Commands:
  serve     run the core (normally started by systemd)
  reset-password <username>
            give a user a new password, for when they forgot it
  version   print the version and exit

Run "thin-ha <command> -h" for the flags of a command.
`

// shutdownTimeout bounds how long in-flight requests may take after a stop signal.
const shutdownTimeout = 5 * time.Second

// DefaultDataDir is the service's only writable directory (arch §3.3).
const DefaultDataDir = "/var/lib/thin-ha"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// run executes one subcommand and returns the process exit code.
func run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return runServe(ctx, args[1:], stderr)
	case "reset-password":
		return runResetPassword(ctx, args[1:], stdout, stderr)
	case "version", "--version", "-version":
		fmt.Fprintln(stdout, version.Long())
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "thin-ha: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
}

// config holds the serve flags other than the HTTP address.
type config struct {
	https    net.Listener // HTTPS listener; nil serves the UI over plain HTTP
	mqttAddr string       // embedded broker listen address (loopback only)
	simFile  string       // scenario to simulate Z2M with; empty runs the real Z2M
	dataDir  string       // the writable state directory (arch §3.3)
	z2mDir   string       // Z2M's install directory (index.js)
	node     string       // the node binary
	port     string       // coordinator serial port; empty detects it
	adapter  string       // coordinator adapter type; empty detects it
	yeelight bool         // run the Yeelight adapter (decision 0013)
	sensibo  bool         // run the Sensibo adapter (decision 0014)
	tsDir    string       // holds tailscaled and tailscale (decision 0015)
	remote   string       // remote listener address (loopback only)
}

func runServe(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("http", ":8080", "address for the HTTP server")
	httpsAddr := fs.String("https", "", "address for the HTTPS server; -http then only redirects to it, unless the settings allow plain HTTP (default: no HTTPS)")
	release := releaseDir()
	var cfg config
	fs.StringVar(&cfg.mqttAddr, "mqtt", broker.DefaultAddr, "address for the embedded MQTT broker (loopback only)")
	fs.StringVar(&cfg.simFile, "sim", "", "run the Zigbee2MQTT simulator with this scenario file instead of Zigbee2MQTT (development and tests)")
	fs.StringVar(&cfg.dataDir, "data", DefaultDataDir, "directory for the database, Zigbee2MQTT's data and automations.json")
	fs.StringVar(&cfg.z2mDir, "z2m", filepath.Join(release, "z2m"), "Zigbee2MQTT install directory")
	fs.StringVar(&cfg.node, "node", filepath.Join(release, "node", "bin", "node"), "Node.js binary that runs Zigbee2MQTT")
	fs.StringVar(&cfg.port, "serial-port", "", "coordinator serial port (default: detect under /dev/serial/by-id)")
	fs.StringVar(&cfg.adapter, "adapter", "", "coordinator adapter type: zstack, ember or deconz (default: detect)")
	fs.BoolVar(&cfg.yeelight, "yeelight", true, "control Yeelight lights on the LAN (with -sim: only the scenario's simulated ones)")
	fs.BoolVar(&cfg.sensibo, "sensibo", true, "control air conditioners through Sensibo's cloud API once an API key is set (with -sim: the scenario's simulated ones)")
	fs.StringVar(&cfg.tsDir, "tailscale", filepath.Join(release, "tailscale"), "directory of the tailscaled and tailscale programs, for remote access (with -sim: simulated)")
	fs.StringVar(&cfg.remote, "remote", "127.0.0.1:8443", "address for requests from remote access (loopback only); it is open only while remote access is on")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !loopbackAddr(cfg.remote) {
		fmt.Fprintln(stderr, "thin-ha: -remote must be a loopback address such as 127.0.0.1:8443")
		return 2
	}

	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		logger.Error("cannot listen", "addr", *addr, "err", err)
		return 1
	}
	if *httpsAddr != "" {
		if cfg.https, err = (&net.ListenConfig{}).Listen(ctx, "tcp", *httpsAddr); err != nil {
			_ = ln.Close()
			logger.Error("cannot listen", "addr", *httpsAddr, "err", err)
			return 1
		}
	}
	if err := serve(ctx, ln, cfg, logger); err != nil {
		logger.Error("serve failed", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
}

// releaseDir is the release the binary runs from: /opt/thin-ha/current when
// installed (bin/thin-ha, node/, z2m/; arch §3.3).
func releaseDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	return filepath.Dir(filepath.Dir(exe))
}

// closeInto runs a close function and keeps its error if err is nil.
func closeInto(err *error, closeFn func() error) {
	if cerr := closeFn(); *err == nil && cerr != nil {
		*err = cerr
	}
}

// serve runs the core on ln until ctx is cancelled, then shuts down
// gracefully. Startup follows arch §8.1.
func serve(ctx context.Context, ln net.Listener, cfg config, logger *slog.Logger) (err error) {
	defer func() {
		if err != nil {
			_ = ln.Close()
			if cfg.https != nil {
				_ = cfg.https.Close()
			}
		}
	}()
	clk := clock.Real{}
	var scenario *sim.Scenario
	if cfg.simFile != "" {
		if scenario, err = sim.LoadFile(cfg.simFile); err != nil {
			return err
		}
	}

	// 1–2. Database, registry and automations.
	db, err := store.Open(ctx, filepath.Join(cfg.dataDir, "db", "thin-ha.db"), migrations.FS)
	if err != nil {
		return err
	}
	defer closeInto(&err, db.Close)
	reg, err := registry.Open(ctx, db)
	if err != nil {
		return err
	}

	// 3. Broker. With the real Z2M, only Z2M's credentials may connect.
	bopts := broker.Options{Addr: cfg.mqttAddr, Logger: logger.With("component", "broker")}
	var creds supervisor.Credentials
	if scenario == nil {
		if creds, err = supervisor.EnsureCredentials(ctx, db); err != nil {
			return err
		}
		bopts.Credentials = &broker.Credentials{Username: creds.Username, Password: creds.Password}
	}
	mq, err := broker.Start(ctx, bopts)
	if err != nil {
		return err
	}
	defer closeInto(&err, mq.Close)

	// The components run until the HTTP server has shut down.
	runCtx, stopComponents := context.WithCancel(context.WithoutCancel(ctx))
	var wg sync.WaitGroup
	failed := make(chan error, 8)
	start := func(name string, run func(context.Context) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := run(runCtx); err != nil {
				failed <- fmt.Errorf("%s: %w", name, err)
			}
		}()
	}
	defer func() { stopComponents(); wg.Wait() }()

	ad := z2m.New(z2m.Options{Bus: mq, Clock: clk, Logger: logger.With("component", "z2m"), Port: cfg.port})
	// The supervisor is built here so that a Zigbee settings change can
	// restart Z2M; it starts in step 6.
	var sup *supervisor.Supervisor
	var eng *automation.Engine
	var users *auth.Manager
	places := &placeCache{}
	var plain atomic.Bool // settings.network.http_enabled
	var settings *system.Manager
	onSettings := func(section string) {
		if section == "network" {
			loadPlainHTTP(ctx, settings, &plain, logger)
		}
		if section == "remote" {
			loadRemoteAdmin(ctx, settings, users, logger)
		}
		if section == "location" || section == "timezone" {
			places.clear()
			if eng != nil {
				eng.Reschedule()
			}
		}
	}
	if scenario == nil {
		sup = supervisor.New(supervisor.Options{Settings: db, Clock: clk, Logger: logger.With("component", "supervisor"),
			Node: cfg.node, Z2MDir: cfg.z2mDir, DataDir: filepath.Join(cfg.dataDir, "z2m"), Port: cfg.port, Adapter: cfg.adapter,
			BaseTopic: z2m.DefaultBaseTopic, MQTTServer: "mqtt://" + mq.Addr(), Credentials: creds, Status: ad.SetProcessStatus})
		automationSettings := onSettings
		onSettings = func(section string) {
			automationSettings(section)
			if section == "zigbee" {
				logger.Info("zigbee settings changed")
				sup.Restart()
			}
		}
	}
	// The Yeelight adapter: the LAN, or with -sim the scenario's fake lights only.
	var yad *yeelight.Adapter
	var more []adapter.Adapter
	if cfg.yeelight {
		yopts := yeelight.Options{Clock: clk, Logger: logger.With("component", "yeelight"), Known: knownDevices(reg, yeelight.Name)}
		if scenario != nil {
			addr, stopFakes, err := startFakeYeelights(ctx, scenario.Yeelights)
			if err != nil {
				return err
			}
			defer stopFakes()
			yopts.SearchAddrs, yopts.ListenAddr = []string{addr}, "-"
		}
		yad = yeelight.New(yopts)
		more = append(more, yad)
	}
	// The Sensibo adapter: Sensibo's cloud API, or with -sim a fake of it.
	var sad *sensibo.Adapter
	if cfg.sensibo {
		key, err := service.LoadCredential(ctx, db, sensibo.Name)
		if err != nil {
			return err
		}
		sopts := sensibo.Options{Clock: clk, Logger: logger.With("component", "sensibo"), Known: knownDevices(reg, sensibo.Name), Key: key}
		if scenario != nil {
			fakeAPI := sensibosim.NewServer(simSensiboKey)
			for _, p := range scenario.Sensibos {
				fakeAPI.Add(sensibosim.NewPod(p.ID, p.Room))
			}
			if err := fakeAPI.Start(ctx); err != nil {
				return err
			}
			defer fakeAPI.Stop()
			sopts.BaseURL = fakeAPI.BaseURL()
			if key == "" && len(scenario.Sensibos) > 0 {
				sopts.Key = simSensiboKey
			}
		}
		sad = sensibo.New(sopts)
		more = append(more, sad)
	}
	users, err = auth.New(ctx, auth.Options{Store: db, Clock: clk, Logger: logger.With("component", "auth")})
	if err != nil {
		return err
	}
	states := state.New(clk, state.NewBus())
	settings = system.NewManager(db, onSettings)
	loadPlainHTTP(ctx, settings, &plain, logger)
	loadRemoteAdmin(ctx, settings, users, logger)
	var certs *system.Certs
	if cfg.https != nil {
		if certs, err = system.NewCerts(system.CertOptions{Files: store.NewFiles(filepath.Join(cfg.dataDir, "tls")), Clock: clk,
			Logger: logger.With("component", "tls")}); err != nil {
			return err
		}
	}
	// Remote access. Its listener opens only while it is on, once api exists.
	var svc *service.Service
	var api *httpapi.Server
	var newServer func(h http.Handler) *http.Server
	mode, err := service.LoadRemoteMode(ctx, db)
	if err != nil {
		return err
	}
	var away *remote.Manager
	ropts := remote.Options{Clock: clk, Logger: logger.With("component", "remote"), Dir: cfg.tsDir, Mode: mode,
		StateDir: filepath.Join(cfg.dataDir, "tailscale"), Socket: filepath.Join(runtimeDir(cfg.dataDir), "tailscaled.sock"),
		OnChange: func(ctx context.Context, st remote.Status) { svc.RemoteChanged(ctx, st) },
		Listen: func(ctx context.Context) (string, func(), error) {
			return serveRemote(ctx, cfg.remote, newServer(httpapi.Remote(api, away.Host)))
		}}
	if scenario != nil {
		fake := tailscalesim.New()
		fake.Auto = true
		ropts.Runner, ropts.Installed = fake, func() bool { return true }
	}
	away = remote.New(ropts)
	var rec *history.Recorder
	svc = service.New(service.Options{Registry: reg, States: states, Adapter: ad, Adapters: more,
		Clock: clk, Logger: logger.With("component", "service"), Settings: settings, History: db, DB: db, Auth: users, Certs: certs, Remote: away, FlushHistory: func(ctx context.Context) { rec.Flush(ctx) }})
	if err := svc.Load(ctx); err != nil {
		logger.Warn("links, scenes, helpers or automations not loaded", "err", err)
	}
	importAutomations(ctx, svc, filepath.Join(cfg.dataDir, legacyAutomations), logger)
	places.settings = settings
	// History: the last recorded states come back before anything reports.
	rec = history.New(history.Options{Store: db, States: states, Entity: reg.Entity, Clock: clk,
		Logger: logger.With("component", "history"),
		RetentionDays: func(ctx context.Context) (int, error) {
			st, err := settings.Get(ctx)
			return st.History.RetentionDays, err
		}})
	if err := rec.Restore(ctx); err != nil {
		logger.Warn("history not restored", "err", err)
	}
	start("history", rec.Run)
	eng = automation.New(automation.Options{Service: svc, Timers: db, Clock: clk, Place: places.get,
		Logger: logger.With("component", "automation")})
	links := link.New(link.Options{Service: svc, Clock: clk, Logger: logger.With("component", "link")})
	start("adapter", ad.Run)
	if yad != nil {
		start("yeelight", yad.Run)
	}
	if sad != nil {
		start("sensibo", sad.Run)
	}
	start("service", svc.Run)
	start("automation", eng.Run)
	start("link", links.Run)
	start("auth", users.Run)
	if certs != nil {
		start("tls", certs.Run)
	}

	// 4. HTTP: the UI works from here; devices are unavailable until Z2M reports.
	api = httpapi.New(httpapi.Options{Clock: clk, Started: clk.Now(), UI: web.Handler(), Service: svc,
		Logger: logger.With("component", "httpapi")})
	newServer = func(h http.Handler) *http.Server {
		return &http.Server{
			Handler:           h,
			ReadHeaderTimeout: 10 * time.Second,
			ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
			BaseContext:       func(net.Listener) context.Context { return ctx },
		}
	}
	// With the simulator nothing is passed on to loopback, and local use goes on.
	lan := httpapi.LAN(api, func() bool { return scenario == nil && away.Active() })
	errc := make(chan error, 2)
	var servers []*http.Server
	if certs == nil {
		srv := newServer(lan)
		servers = append(servers, srv)
		go func() { errc <- srv.Serve(ln) }()
	} else {
		_, port, err := net.SplitHostPort(cfg.https.Addr().String())
		if err != nil {
			return err
		}
		plainSrv, srv := newServer(httpapi.PlainHTTP(lan, port, plain.Load)), newServer(lan)
		srv.TLSConfig = certs.Config()
		// Browsers that don't trust the CA yet end every handshake with an
		// error; that is not worth a warning each.
		srv.ErrorLog = slog.NewLogLogger(logger.Handler(), slog.LevelDebug)
		servers = append(servers, plainSrv, srv)
		go func() { errc <- plainSrv.Serve(ln) }()
		go func() { errc <- srv.ServeTLS(cfg.https, "", "") }()
	}

	start("remote", away.Run)

	// 5. Ready, then keep systemd's watchdog fed.
	if err := sdNotify("READY=1"); err != nil {
		logger.Warn("sd_notify failed", "err", err)
	}
	if every := watchdogInterval(); every > 0 {
		start("watchdog", func(ctx context.Context) error { return watchdog(ctx, clk, every) })
	}

	// 6. Zigbee2MQTT, or the simulator in its place.
	if scenario != nil {
		start("sim", sim.New(mq, clk, scenario, logger.With("component", "sim")).Run)
	} else {
		start("supervisor", sup.Run)
	}
	logger.Info("started", "addr", ln.Addr().String(), "https", certs != nil, "mqtt_addr", mq.Addr(), "version", version.String(),
		"automations", len(svc.Automations()), "simulator", scenario != nil)

	var failure error
	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case failure = <-failed:
		logger.Error("component failed, stopping", "err", failure)
	case <-ctx.Done():
	}

	_ = sdNotify("STOPPING=1")
	api.CloseConnections()
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	for _, srv := range servers {
		if e := srv.Shutdown(shutdownCtx); err == nil {
			err = e
		}
	}
	for range servers {
		if e := <-errc; !errors.Is(e, http.ErrServerClosed) && err == nil {
			err = e
		}
	}
	if err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	return failure
}

// loopbackAddr reports whether addr is an IP address of this machine only.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

// runtimeDir is systemd's RuntimeDirectory, or the data directory without
// systemd.
func runtimeDir(dataDir string) string {
	if dir, _, _ := strings.Cut(os.Getenv("RUNTIME_DIRECTORY"), ":"); dir != "" {
		return dir
	}
	return dataDir
}

// serveRemote opens the remote listener, which only tailscaled connects to.
// It is loopback and plain HTTP; TLS ends in tailscaled.
func serveRemote(ctx context.Context, addr string, srv *http.Server) (string, func(), error) {
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return "", nil, err
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(ln) // ends with stop
	}()
	return ln.Addr().String(), func() {
		_ = srv.Close() // WebSockets end with tailscaled's connections
		<-done
	}, nil
}

// loadPlainHTTP reads whether the UI may be used over plain HTTP. If the
// settings can't be read, it keeps the last answer (at first: no).
func loadPlainHTTP(ctx context.Context, settings *system.Manager, plain *atomic.Bool, logger *slog.Logger) {
	st, err := settings.Get(ctx)
	if err != nil {
		logger.Warn("network settings not read", "err", err)
		return
	}
	plain.Store(st.Network.HTTPEnabled)
}

// loadRemoteAdmin applies whether admins keep their role through remote
// access. If the settings can't be read, it keeps the last answer (at first:
// no).
func loadRemoteAdmin(ctx context.Context, settings *system.Manager, users *auth.Manager, logger *slog.Logger) {
	st, err := settings.Get(ctx)
	if err != nil {
		logger.Warn("remote settings not read", "err", err)
		return
	}
	users.SetRemoteAdmin(st.Remote.AllowAdmin)
}

// legacyAutomations is the M1 rule file, imported once (decision 0011).
const legacyAutomations = "automations.json"

// importAutomations moves the automations of the M1 rule file into the
// database and renames the file. A broken file or document is logged and
// skipped: the hub keeps running without it.
func importAutomations(ctx context.Context, svc *service.Service, path string, logger *slog.Logger) {
	data, err := store.TakeLegacyFile(path)
	if err != nil || data == nil {
		if err != nil {
			logger.Error("automations file not imported", "path", path, "err", err)
		}
		return
	}
	var docs []json.RawMessage
	if err := json.Unmarshal(data, &docs); err != nil {
		logger.Error("automations file not imported", "path", path, "err", err)
		return
	}
	n := svc.ImportAutomations(ctx, docs)
	logger.Info("automations file imported", "path", path, "imported", n, "skipped", len(docs)-n)
}

// placeCache keeps the timezone and location of the settings for the
// automation engine; a settings change clears it.
type placeCache struct {
	settings *system.Manager
	mu       sync.Mutex
	place    *scheduler.Place
}

func (c *placeCache) clear() {
	c.mu.Lock()
	c.place = nil
	c.mu.Unlock()
}

func (c *placeCache) get() scheduler.Place {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.place != nil {
		return *c.place
	}
	p := scheduler.Place{Loc: time.UTC}
	if c.settings == nil {
		return p
	}
	st, err := c.settings.Get(context.Background())
	if err != nil {
		return p // not cached: the next call tries again
	}
	if loc, err := time.LoadLocation(st.Timezone); err == nil {
		p.Loc = loc
	}
	p.Lat, p.Lon = st.Location.Latitude, st.Location.Longitude
	p.Has = p.Lat != 0 || p.Lon != 0
	c.place = &p
	return p
}

// knownDevices returns the registry's devices of one adapter, as the
// adapter describes them, so it lists them before it finds them again.
func knownDevices(reg *registry.Registry, name string) []adapter.Device {
	var out []adapter.Device
	for _, d := range reg.Devices() {
		if d.Adapter != name || d.Status == registry.StatusRemoved {
			continue
		}
		dev := adapter.Device{ID: d.ID, Manufacturer: d.Manufacturer, Model: d.Model, Firmware: d.Firmware,
			PowerSource: d.PowerSource, Interview: adapter.InterviewSuccessful, Supported: d.Status != registry.StatusUnsupported}
		for _, id := range reg.EntityIDs(d.ID) {
			e, ok := reg.Entity(id)
			if !ok || e.Missing {
				continue
			}
			attrs := map[string]any{}
			_ = json.Unmarshal(e.Capabilities, &attrs) // stored capabilities are always a JSON object
			dev.Capabilities = append(dev.Capabilities, adapter.Capability{Key: e.Property, Domain: e.Domain,
				DeviceClass: e.DeviceClass, Attributes: attrs})
		}
		out = append(out, dev)
	}
	return out
}

// simSensiboKey is the API key of the simulated Sensibo account.
const simSensiboKey = "sim-sensibo-key"

// startFakeYeelights starts a scenario's simulated Yeelights and the
// responder that answers searches for them. It returns where to search.
func startFakeYeelights(ctx context.Context, list []sim.YeelightDevice) (string, func(), error) {
	var devs []*yeesim.Device
	stop := func() {
		for _, d := range devs {
			d.Stop()
		}
	}
	for _, y := range list {
		d := yeesim.NewDevice(y.ID, y.Model)
		if err := d.Start(ctx); err != nil {
			stop()
			return "", nil, err
		}
		devs = append(devs, d)
	}
	resp, err := yeesim.NewResponder(devs...)
	if err != nil {
		stop()
		return "", nil, err
	}
	return resp.Addr(), func() { resp.Close(); stop() }, nil
}

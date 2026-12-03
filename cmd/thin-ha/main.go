// Command thin-ha is the thin-HA core: one static binary that serves the UI
// and API, runs the automation engine and supervises Zigbee2MQTT
// (stack.md §2.1). This file wires the components and handles subcommands.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/stavhadas/thin-ha/internal/broker"
	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/httpapi"
	"github.com/stavhadas/thin-ha/internal/version"
	"github.com/stavhadas/thin-ha/internal/web"
	"github.com/stavhadas/thin-ha/sim"
)

const usage = `Usage: thin-ha <command> [flags]

Commands:
  serve     run the core (normally started by systemd)
  version   print the version and exit

Run "thin-ha <command> -h" for the flags of a command.
`

// shutdownTimeout bounds how long in-flight requests may take after a stop signal.
const shutdownTimeout = 5 * time.Second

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
	mqttAddr string // embedded broker listen address (loopback only)
	simFile  string // scenario to simulate Z2M with; empty for none
}

func runServe(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("http", ":8080", "address for the HTTP server")
	var cfg config
	fs.StringVar(&cfg.mqttAddr, "mqtt", broker.DefaultAddr, "address for the embedded MQTT broker (loopback only)")
	fs.StringVar(&cfg.simFile, "sim", "", "run the Zigbee2MQTT simulator with this scenario file (development and tests)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", *addr)
	if err != nil {
		logger.Error("cannot listen", "addr", *addr, "err", err)
		return 1
	}
	if err := serve(ctx, ln, cfg, logger); err != nil {
		logger.Error("serve failed", "err", err)
		return 1
	}
	logger.Info("stopped")
	return 0
}

// serve runs the core on ln until ctx is cancelled, then shuts down gracefully.
func serve(ctx context.Context, ln net.Listener, cfg config, logger *slog.Logger) (err error) {
	defer func() {
		if err != nil {
			_ = ln.Close()
		}
	}()
	clk := clock.Real{}

	mq, err := broker.Start(ctx, broker.Options{Addr: cfg.mqttAddr, Logger: logger.With("component", "broker")})
	if err != nil {
		return err
	}
	defer func() {
		if cerr := mq.Close(); err == nil && cerr != nil {
			err = cerr
		}
	}()

	if cfg.simFile != "" {
		var stopSim func() error
		stopSim, err = startSim(ctx, mq, clk, cfg.simFile, logger)
		if err != nil {
			return err
		}
		defer func() {
			if serr := stopSim(); err == nil && serr != nil {
				err = serr
			}
		}()
	}

	api := httpapi.New(httpapi.Options{Clock: clk, Started: clk.Now(), UI: web.Handler()})
	srv := &http.Server{
		Handler:           api,
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	logger.Info("started", "addr", ln.Addr().String(), "mqtt_addr", mq.Addr(), "version", version.String())

	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	err = srv.Shutdown(shutdownCtx)
	if serveErr := <-errc; !errors.Is(serveErr, http.ErrServerClosed) && err == nil {
		err = serveErr
	}
	if err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}
	return nil
}

// startSim runs the Zigbee2MQTT simulator on the broker. The returned
// function stops it and waits for it to finish.
func startSim(ctx context.Context, bus sim.Bus, clk clock.Clock, file string, logger *slog.Logger) (func() error, error) {
	sc, err := sim.LoadFile(file)
	if err != nil {
		return nil, err
	}
	s := sim.New(bus, clk, sc, logger.With("component", "sim"))
	simCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- s.Run(simCtx) }()
	return func() error { cancel(); return <-done }, nil
}

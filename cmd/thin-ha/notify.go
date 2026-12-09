package main

import (
	"context"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// sdNotify sends a state such as READY=1 to systemd (sd_notify(3)). It
// does nothing when the service doesn't run under systemd's notify
// protocol. Inlined rather than a dependency (stack.md §3 #8).
func sdNotify(state string) error {
	sock := os.Getenv("NOTIFY_SOCKET")
	if sock == "" {
		return nil
	}
	if sock[0] == '@' { // abstract namespace
		sock = "\x00" + sock[1:]
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_, err = conn.Write([]byte(state))
	return err
}

// watchdogInterval is half of systemd's WatchdogSec, or 0 when the
// watchdog is off or meant for another process.
func watchdogInterval() time.Duration {
	usec, err := strconv.ParseInt(os.Getenv("WATCHDOG_USEC"), 10, 64)
	if err != nil || usec <= 0 {
		return 0
	}
	if pid := os.Getenv("WATCHDOG_PID"); pid != "" && pid != strconv.Itoa(os.Getpid()) {
		return 0
	}
	return time.Duration(usec) * time.Microsecond / 2
}

// watchdog tells systemd the core is alive every interval until ctx ends.
func watchdog(ctx context.Context, clk clock.Clock, every time.Duration) error {
	for {
		if err := sdNotify("WATCHDOG=1"); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return nil
		case <-clk.After(every):
		}
	}
}

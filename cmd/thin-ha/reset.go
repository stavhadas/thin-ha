package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/stavhadas/thin-ha/internal/auth"
	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/migrations"
)

// isRoot is a variable for the tests.
var isRoot = func() bool { return os.Geteuid() == 0 }

// runResetPassword gives a user a new random password and prints it
// (decision 0016). It also works while the hub runs.
func runResetPassword(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("reset-password", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dataDir := fs.String("data", DefaultDataDir, "the hub's data directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(stderr, "Usage: thin-ha reset-password [--data dir] <username>")
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "thin-ha: "+format+"\n", a...)
		return 1
	}
	if isRoot() {
		// SQLite would leave files in db/ that the hub's user can't write.
		return fail("run this as the hub's user: sudo -u thinha %s reset-password %s", os.Args[0], fs.Arg(0))
	}
	path := filepath.Join(*dataDir, "db", "thin-ha.db")
	if _, err := os.Stat(path); err != nil {
		return fail("no hub database: %v", err)
	}
	db, err := store.Open(ctx, path, migrations.FS)
	if err != nil {
		return fail("%v", err)
	}
	defer func() { _ = db.Close() }()
	password, err := auth.ResetPassword(ctx, db, fs.Arg(0))
	if errors.Is(err, auth.ErrNotFound) {
		return fail("no user %q", fs.Arg(0))
	}
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(stdout, "New password for %s: %s\nLog in with it, then change it in Settings > Users & access.\n", fs.Arg(0), password)
	return 0
}

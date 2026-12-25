package store

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/migrations"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

// open opens path with fsys, or with the real migrations if fsys is nil.
func open(t *testing.T, path string, fsys fs.FS) *DB {
	t.Helper()
	if fsys == nil {
		fsys = migrations.FS
	}
	db, err := Open(context.Background(), path, fsys)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestOpenAppliesMigrationsOnce(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "thin-ha.db")

	db := open(t, path, nil)
	v, err := db.SchemaVersion(ctx)
	if err != nil || v != 5 {
		t.Fatalf("version = %d, %v; want 5", v, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening applies nothing new and keeps the data.
	db = open(t, path, nil)
	var rows int
	if err := db.sql.QueryRowContext(ctx, `SELECT count(*) FROM schema_version`).Scan(&rows); err != nil || rows != 5 {
		t.Fatalf("schema_version rows = %d, %v; want 5", rows, err)
	}
}

func TestPragmas(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "p.db"), nil)
	for _, c := range []struct{ pragma, want string }{
		{"journal_mode", "wal"},
		{"synchronous", "1"}, // NORMAL
		{"foreign_keys", "1"},
		{"busy_timeout", "5000"},
	} {
		var got string
		if err := db.sql.QueryRowContext(ctx, "PRAGMA "+c.pragma).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("PRAGMA %s = %s, want %s", c.pragma, got, c.want)
		}
	}
	// Foreign keys are enforced: an entity can't point to a missing device.
	_, err := db.sql.ExecContext(ctx,
		`INSERT INTO entities (id, device_id, domain, property) VALUES ('switch.x_state', '0x0000000000000001', 'switch', 'state')`)
	if err == nil {
		t.Error("insert with a missing device succeeded; want a foreign-key error")
	}
}

func TestMigrationErrors(t *testing.T) {
	ok := &fstest.MapFile{Data: []byte(`CREATE TABLE a (x INTEGER) STRICT;`)}
	for _, c := range []struct {
		name string
		fsys fstest.MapFS
	}{
		{"gap", fstest.MapFS{"0001_a.sql": ok, "0003_c.sql": ok}},
		{"duplicate", fstest.MapFS{"0001_a.sql": ok, "0001_b.sql": ok}},
		{"starts at 2", fstest.MapFS{"0002_b.sql": ok}},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, err := Open(context.Background(), filepath.Join(t.TempDir(), "e.db"), c.fsys)
			if err == nil {
				_ = db.Close()
				t.Fatal("Open succeeded; want a numbering error")
			}
		})
	}
}

func TestFailedMigrationRollsBack(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	fsys := fstest.MapFS{
		"0001_a.sql": {Data: []byte(`CREATE TABLE a (x INTEGER) STRICT;`)},
		"0002_b.sql": {Data: []byte(`CREATE TABLE b (x INTEGER) STRICT; INSERT INTO nope VALUES (1);`)},
	}
	if db, err := Open(ctx, path, fsys); err == nil {
		_ = db.Close()
		t.Fatal("Open succeeded; want the 0002 failure")
	}

	// 0001 stays applied; 0002 left nothing behind.
	db := open(t, path, fstest.MapFS{"0001_a.sql": fsys["0001_a.sql"]})
	if v, _ := db.SchemaVersion(ctx); v != 1 {
		t.Errorf("version = %d, want 1", v)
	}
	var n int
	if err := db.sql.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE name = 'b'`).Scan(&n); err != nil || n != 0 {
		t.Errorf("table b exists after a failed migration (%d, %v)", n, err)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "n.db")
	db := open(t, path, nil)
	if _, err := db.sql.ExecContext(ctx, `INSERT INTO schema_version VALUES (99, 'x')`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	_, err := Open(ctx, path, migrations.FS)
	if !errors.Is(err, ErrSchemaNewer) {
		t.Fatalf("err = %v, want ErrSchemaNewer", err)
	}
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "s.db"), nil)

	if _, ok, err := db.Setting(ctx, "zigbee.network"); ok || err != nil {
		t.Fatalf("missing key: ok=%v err=%v", ok, err)
	}
	for _, v := range []string{`{"pan_id":4660}`, `{"pan_id":1}`} {
		if err := db.PutSetting(ctx, "zigbee.network", json.RawMessage(v)); err != nil {
			t.Fatal(err)
		}
		got, ok, err := db.Setting(ctx, "zigbee.network")
		if err != nil || !ok || string(got) != v {
			t.Fatalf("Setting = %s, %v, %v; want %s", got, ok, err, v)
		}
	}
	if err := db.PutSetting(ctx, "bad", json.RawMessage(`{`)); err == nil {
		t.Error("PutSetting accepted invalid JSON")
	}
}

func TestSnapshot(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db := open(t, filepath.Join(dir, "live.db"), nil)
	if err := db.PutSetting(ctx, "k", json.RawMessage(`"v"`)); err != nil {
		t.Fatal(err)
	}

	snap := filepath.Join(dir, "snap.db")
	if err := db.Snapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := db.Snapshot(ctx, snap); err == nil {
		t.Error("snapshot over an existing file succeeded")
	}
	if _, err := os.Stat(snap); err != nil {
		t.Fatal(err)
	}

	copyDB := open(t, snap, nil)
	if v, ok, err := copyDB.Setting(ctx, "k"); err != nil || !ok || string(v) != `"v"` {
		t.Errorf("snapshot setting = %s, %v, %v", v, ok, err)
	}
}

// TestUpgradeKeepsData opens a database of 0.5 (before users) with the
// current migrations.
func TestUpgradeKeepsData(t *testing.T) {
	old := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_history.sql", "0003_automations.sql"} {
		data, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: data}
	}
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a.db")
	db := open(t, path, old)
	if err := db.PutSetting(ctx, "settings.timezone", []byte(`"Asia/Jerusalem"`)); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path, migrations.FS)
	if v, ok, err := db.Setting(ctx, "settings.timezone"); string(v) != `"Asia/Jerusalem"` || !ok || err != nil {
		t.Errorf("setting after the upgrade = %s, %v, %v", v, ok, err)
	}
	if users, err := db.Users(ctx); len(users) != 0 || err != nil {
		t.Errorf("Users = %v, %v", users, err)
	}
}

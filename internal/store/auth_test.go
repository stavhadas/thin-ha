package store

import (
	"context"
	"io/fs"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stavhadas/thin-ha/migrations"
)

func TestAuthRows(t *testing.T) {
	ctx := context.Background()
	db := open(t, filepath.Join(t.TempDir(), "a.db"), nil)
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := UserRow{ID: "usr_a", Username: "ana", DisplayName: "Ana", Role: "admin", PwHash: "h1", CreatedAt: 1}
	b := UserRow{ID: "usr_b", Username: "ben", DisplayName: "Ben", Role: "user", PwHash: "h2", CreatedAt: 2}
	check(db.InsertUser(ctx, a))
	check(db.InsertUser(ctx, b))
	if err := db.InsertUser(ctx, UserRow{ID: "usr_c", Username: "ana", Role: "user"}); err == nil {
		t.Fatal("a duplicate username must fail")
	}
	for _, s := range []SessionRow{
		{ID: "ses_1", IDHash: "s1", UserID: "usr_a", CreatedAt: 1, LastSeen: 1, UserAgent: "ua", IP: "10.0.0.2"},
		{ID: "ses_2", IDHash: "s2", UserID: "usr_a", CreatedAt: 2, LastSeen: 2},
		{ID: "ses_3", IDHash: "s3", UserID: "usr_b", CreatedAt: 3, LastSeen: 3, Remote: true},
	} {
		check(db.InsertSession(ctx, s))
	}
	if err := db.InsertSession(ctx, SessionRow{ID: "ses_4", IDHash: "s4", UserID: "usr_nobody"}); err == nil {
		t.Fatal("a session needs a user")
	}
	check(db.InsertToken(ctx, TokenRow{ID: "tok_1", TokenHash: "t1", UserID: "usr_b", Name: "script", CreatedAt: 4, RemoteAllowed: true}))
	check(db.TouchAuth(ctx, map[string]int64{"ses_1": 50}, map[string]int64{"tok_1": 60}))

	sessions, err := db.Sessions(ctx)
	check(err)
	if len(sessions) != 3 || sessions[0].LastSeen != 50 || sessions[0].UserAgent != "ua" || sessions[0].IP != "10.0.0.2" || sessions[0].Remote || !sessions[2].Remote {
		t.Fatalf("sessions = %+v", sessions)
	}
	tokens, err := db.Tokens(ctx)
	check(err)
	if len(tokens) != 1 || tokens[0].LastUsed != 60 || !tokens[0].RemoteAllowed {
		t.Fatalf("tokens = %+v", tokens)
	}

	// A new password keeps only the session it was changed from.
	check(db.SetPassword(ctx, "usr_a", "h3", "ses_2"))
	check(db.UpdateUser(ctx, "usr_a", "Ana B", "user"))
	users, err := db.Users(ctx)
	check(err)
	if len(users) != 2 || users[0].PwHash != "h3" || users[0].DisplayName != "Ana B" || users[0].Role != "user" {
		t.Fatalf("users = %+v", users)
	}
	if sessions, _ = db.Sessions(ctx); len(sessions) != 2 || sessions[0].ID != "ses_2" {
		t.Fatalf("sessions = %+v", sessions)
	}

	// Deleting a user takes their sessions and tokens along.
	check(db.DeleteUser(ctx, "usr_b"))
	check(db.DeleteSessions(ctx, "ses_2"))
	sessions, _ = db.Sessions(ctx)
	tokens, _ = db.Tokens(ctx)
	if len(sessions) != 0 || len(tokens) != 0 {
		t.Fatalf("left over: %+v %+v", sessions, tokens)
	}
	check(db.InsertToken(ctx, TokenRow{ID: "tok_2", TokenHash: "t2", UserID: "usr_a", Name: "x"}))
	if tokens, _ = db.Tokens(ctx); len(tokens) != 1 || tokens[0].LastUsed != 0 {
		t.Fatalf("tokens = %+v", tokens)
	}
	check(db.DeleteToken(ctx, "tok_2"))
}

// TestAuthMigrationKeepsData upgrades a database written before users
// existed.
func TestAuthMigrationKeepsData(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "old.db")
	old := fstest.MapFS{}
	for _, name := range []string{"0001_init.sql", "0002_history.sql", "0003_automations.sql"} {
		b, err := fs.ReadFile(migrations.FS, name)
		if err != nil {
			t.Fatal(err)
		}
		old[name] = &fstest.MapFile{Data: b}
	}
	db := open(t, path, old)
	if err := db.InsertArea(ctx, AreaRow{ID: "area_1", Name: "Hall"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = open(t, path, nil)
	var name string
	if err := db.sql.QueryRowContext(ctx, `SELECT name FROM areas`).Scan(&name); err != nil || name != "Hall" {
		t.Fatalf("area = %q, %v", name, err)
	}
	if users, err := db.Users(ctx); err != nil || len(users) != 0 {
		t.Fatalf("users = %v, %v", users, err)
	}
}

package store

import (
	"context"
	"database/sql"
	"fmt"
)

// UserRow is a row of users. Times are Unix milliseconds.
type UserRow struct {
	ID, Username, DisplayName, Role, PwHash string
	CreatedAt                               int64
}

// SessionRow is a row of sessions.
type SessionRow struct {
	ID, IDHash, UserID  string
	CreatedAt, LastSeen int64
	UserAgent, IP       string
	Remote              bool // started through remote access (FR-67)
}

// TokenRow is a row of api_tokens. LastUsed is 0 for a token never used.
type TokenRow struct {
	ID, TokenHash, UserID, Name string
	CreatedAt, LastUsed         int64
	RemoteAllowed               bool // also works through remote access (FR-67)
}

// Users returns every user, oldest first.
func (db *DB) Users(ctx context.Context) ([]UserRow, error) {
	return queryAll(ctx, db, "users",
		`SELECT id, username, display_name, role, pw_hash, created_at FROM users ORDER BY created_at, id`,
		func(r *sql.Rows, u *UserRow) error {
			return r.Scan(&u.ID, &u.Username, &u.DisplayName, &u.Role, &u.PwHash, &u.CreatedAt)
		})
}

// Sessions returns every session, oldest first.
func (db *DB) Sessions(ctx context.Context) ([]SessionRow, error) {
	return queryAll(ctx, db, "sessions",
		`SELECT id, id_hash, user_id, created_at, last_seen, user_agent, ip, origin = 'remote' FROM sessions ORDER BY created_at, id`,
		func(r *sql.Rows, s *SessionRow) error {
			return r.Scan(&s.ID, &s.IDHash, &s.UserID, &s.CreatedAt, &s.LastSeen, &s.UserAgent, &s.IP, &s.Remote)
		})
}

// Tokens returns every API token, oldest first.
func (db *DB) Tokens(ctx context.Context) ([]TokenRow, error) {
	return queryAll(ctx, db, "tokens",
		`SELECT id, token_hash, user_id, name, created_at, coalesce(last_used, 0), remote_allowed FROM api_tokens ORDER BY created_at, id`,
		func(r *sql.Rows, t *TokenRow) error {
			return r.Scan(&t.ID, &t.TokenHash, &t.UserID, &t.Name, &t.CreatedAt, &t.LastUsed, &t.RemoteAllowed)
		})
}

// InsertUser adds a user.
func (db *DB) InsertUser(ctx context.Context, u UserRow) error {
	return db.exec(ctx, "adding user "+u.ID,
		`INSERT INTO users (id, username, display_name, role, pw_hash, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, u.Username, u.DisplayName, u.Role, u.PwHash, u.CreatedAt)
}

// UpdateUser writes a user's display name and role.
func (db *DB) UpdateUser(ctx context.Context, id, displayName, role string) error {
	return db.exec(ctx, "updating user "+id, `UPDATE users SET display_name = ?, role = ? WHERE id = ?`, displayName, role, id)
}

// DeleteUser deletes a user with their sessions and tokens (ON DELETE CASCADE).
func (db *DB) DeleteUser(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting user "+id, `DELETE FROM users WHERE id = ?`, id)
}

// SetPassword writes a user's password hash and deletes their sessions
// except keepSession ("" keeps none), in one transaction.
func (db *DB) SetPassword(ctx context.Context, userID, pwHash, keepSession string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		if _, err := t.ExecContext(ctx, `UPDATE users SET pw_hash = ? WHERE id = ?`, pwHash, userID); err != nil {
			return fmt.Errorf("setting the password of %s: %w", userID, err)
		}
		if _, err := t.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id <> ?`, userID, keepSession); err != nil {
			return fmt.Errorf("revoking the sessions of %s: %w", userID, err)
		}
		return nil
	})
}

// InsertSession adds a session.
func (db *DB) InsertSession(ctx context.Context, s SessionRow) error {
	origin := "lan"
	if s.Remote {
		origin = "remote"
	}
	return db.exec(ctx, "adding session "+s.ID,
		`INSERT INTO sessions (id, id_hash, user_id, created_at, last_seen, user_agent, ip, origin) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		s.ID, s.IDHash, s.UserID, s.CreatedAt, s.LastSeen, s.UserAgent, s.IP, origin)
}

// DeleteSessions deletes sessions by ID in one transaction.
func (db *DB) DeleteSessions(ctx context.Context, ids ...string) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		for _, id := range ids {
			if _, err := t.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id); err != nil {
				return fmt.Errorf("deleting session %s: %w", id, err)
			}
		}
		return nil
	})
}

// InsertToken adds an API token.
func (db *DB) InsertToken(ctx context.Context, k TokenRow) error {
	return db.exec(ctx, "adding token "+k.ID,
		`INSERT INTO api_tokens (id, token_hash, user_id, name, created_at, remote_allowed) VALUES (?, ?, ?, ?, ?, ?)`,
		k.ID, k.TokenHash, k.UserID, k.Name, k.CreatedAt, k.RemoteAllowed)
}

// DeleteToken deletes an API token.
func (db *DB) DeleteToken(ctx context.Context, id string) error {
	return db.exec(ctx, "deleting token "+id, `DELETE FROM api_tokens WHERE id = ?`, id)
}

// TouchAuth writes when sessions and tokens (ID → Unix milliseconds) were
// last used, in one transaction.
func (db *DB) TouchAuth(ctx context.Context, sessions, tokens map[string]int64) error {
	return db.tx(ctx, func(t *sql.Tx) error {
		for id, at := range sessions {
			if _, err := t.ExecContext(ctx, `UPDATE sessions SET last_seen = ? WHERE id = ?`, at, id); err != nil {
				return fmt.Errorf("touching session %s: %w", id, err)
			}
		}
		for id, at := range tokens {
			if _, err := t.ExecContext(ctx, `UPDATE api_tokens SET last_used = ? WHERE id = ?`, at, id); err != nil {
				return fmt.Errorf("touching token %s: %w", id, err)
			}
		}
		return nil
	})
}

// queryAll reads every row of a query with scan.
func queryAll[T any](ctx context.Context, db *DB, what, query string, scan func(*sql.Rows, *T) error) ([]T, error) {
	rows, err := db.sql.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		var v T
		if err := scan(rows, &v); err != nil {
			return nil, fmt.Errorf("reading %s: %w", what, err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading %s: %w", what, err)
	}
	return out, nil
}

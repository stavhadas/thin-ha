package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

// Setting returns the JSON value stored under key, and false if there is none.
func (db *DB) Setting(ctx context.Context, key string) (json.RawMessage, bool, error) {
	var v string
	err := db.sql.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("reading setting %s: %w", key, err)
	}
	return json.RawMessage(v), true, nil
}

// PutSetting stores value under key, replacing any earlier value. value must be valid JSON.
func (db *DB) PutSetting(ctx context.Context, key string, value json.RawMessage) error {
	if !json.Valid(value) {
		return fmt.Errorf("setting %s: value is not valid JSON", key)
	}
	return db.tx(ctx, func(t *sql.Tx) error {
		_, err := t.ExecContext(ctx,
			`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT (key) DO UPDATE SET value = excluded.value`,
			key, string(value))
		if err != nil {
			return fmt.Errorf("writing setting %s: %w", key, err)
		}
		return nil
	})
}

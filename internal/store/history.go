package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

// HistoryState is one history_states row.
type HistoryState struct {
	EntityID string
	At       time.Time
	State    json.RawMessage // a JSON string, number or null
	Attrs    json.RawMessage // a JSON object of numeric attributes, or nil
}

// HistoryEvent is one history_events (logbook) row.
type HistoryEvent struct {
	ID       int64
	At       time.Time
	Kind     string
	EntityID string // "" if none
	DeviceID string // "" if none
	Data     json.RawMessage
}

// AppendHistory writes a batch of states and events in one transaction
// (arch §9).
func (db *DB) AppendHistory(ctx context.Context, states []HistoryState, events []HistoryEvent) error {
	if len(states)+len(events) == 0 {
		return nil
	}
	return db.tx(ctx, func(t *sql.Tx) error {
		if len(states) > 0 {
			st, err := t.PrepareContext(ctx, `INSERT INTO history_states (entity_id, ts, state, attrs) VALUES (?, ?, ?, ?)`)
			if err != nil {
				return fmt.Errorf("appending history: %w", err)
			}
			defer func() { _ = st.Close() }()
			for _, s := range states {
				var attrs any
				if len(s.Attrs) > 0 {
					attrs = string(s.Attrs)
				}
				if _, err := st.ExecContext(ctx, s.EntityID, s.At.UnixMilli(), string(s.State), attrs); err != nil {
					return fmt.Errorf("appending history of %s: %w", s.EntityID, err)
				}
			}
		}
		if len(events) > 0 {
			ev, err := t.PrepareContext(ctx, `INSERT INTO history_events (ts, kind, entity_id, device_id, data) VALUES (?, ?, ?, ?, ?)`)
			if err != nil {
				return fmt.Errorf("appending logbook: %w", err)
			}
			defer func() { _ = ev.Close() }()
			for _, e := range events {
				data := string(e.Data)
				if data == "" {
					data = "{}"
				}
				if _, err := ev.ExecContext(ctx, e.At.UnixMilli(), e.Kind, nullString(e.EntityID), nullString(e.DeviceID), data); err != nil {
					return fmt.Errorf("appending logbook %s: %w", e.Kind, err)
				}
			}
		}
		return nil
	})
}

// PurgeHistory deletes up to batch state rows and batch logbook rows older
// than before, and returns how many rows it deleted. Callers repeat it until
// it returns less than batch, so each transaction stays short.
func (db *DB) PurgeHistory(ctx context.Context, before time.Time, batch int) (int64, error) {
	var n int64
	err := db.tx(ctx, func(t *sql.Tx) error {
		for _, q := range []string{
			`DELETE FROM history_states WHERE rowid IN (SELECT rowid FROM history_states WHERE ts < ? ORDER BY rowid LIMIT ?)`,
			`DELETE FROM history_events WHERE rowid IN (SELECT rowid FROM history_events WHERE ts < ? ORDER BY rowid LIMIT ?)`,
		} {
			res, err := t.ExecContext(ctx, q, before.UnixMilli(), batch)
			if err != nil {
				return fmt.Errorf("purging history: %w", err)
			}
			k, _ := res.RowsAffected()
			n = max(n, k)
		}
		return nil
	})
	return n, err
}

// LatestHistoryStates returns the newest history_states row of each entity.
func (db *DB) LatestHistoryStates(ctx context.Context) ([]HistoryState, error) {
	rows, err := db.sql.QueryContext(ctx, `
		SELECT h.entity_id, h.ts, h.state, h.attrs
		FROM history_states h
		JOIN (SELECT entity_id, max(ts) AS ts FROM history_states GROUP BY entity_id) m
		  ON m.entity_id = h.entity_id AND m.ts = h.ts
		ORDER BY h.entity_id, h.rowid`)
	if err != nil {
		return nil, fmt.Errorf("reading latest history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []HistoryState
	for rows.Next() {
		var (
			s     HistoryState
			ts    int64
			state string
			attrs sql.NullString
		)
		if err := rows.Scan(&s.EntityID, &ts, &state, &attrs); err != nil {
			return nil, fmt.Errorf("reading latest history: %w", err)
		}
		s.At, s.State = time.UnixMilli(ts).UTC(), json.RawMessage(state)
		if attrs.Valid {
			s.Attrs = json.RawMessage(attrs.String)
		}
		// Two rows with the same newest ts: the later one (higher rowid) wins.
		if n := len(out); n > 0 && out[n-1].EntityID == s.EntityID {
			out[n-1] = s
			continue
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading latest history: %w", err)
	}
	return out, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

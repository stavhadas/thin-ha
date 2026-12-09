package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"time"
)

// HistoryState is one history_states row.
type HistoryState struct {
	Seq      int64 // rowid; set when read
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
			st, err := t.PrepareContext(ctx, `INSERT INTO history_states (eid, ts, state, attrs)
				VALUES ((SELECT id FROM history_entities WHERE entity_id = ?), ?, ?, ?)`)
			if err != nil {
				return fmt.Errorf("appending history: %w", err)
			}
			defer func() { _ = st.Close() }()
			known := map[string]bool{}
			for _, s := range states {
				if !known[s.EntityID] {
					if _, err := t.ExecContext(ctx, `INSERT INTO history_entities (entity_id) VALUES (?) ON CONFLICT DO NOTHING`, s.EntityID); err != nil {
						return fmt.Errorf("appending history of %s: %w", s.EntityID, err)
					}
					known[s.EntityID] = true
				}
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

// LatestHistoryStates returns the newest row of each entity among the rows
// recorded in the window before the newest row of all. The recorder writes
// every entity at least once per window (keyframes), so this is every
// entity's last recorded state.
func (db *DB) LatestHistoryStates(ctx context.Context, window time.Duration) ([]HistoryState, error) {
	return db.latest(ctx, `
		WITH m AS (
			SELECT eid, max(ts) AS ts FROM history_states
			WHERE ts >= (SELECT max(ts) FROM history_states) - ?1
			GROUP BY eid)
		SELECT h.rowid, e.entity_id, h.ts, h.state, h.attrs FROM m
		JOIN history_states h ON h.ts = m.ts AND h.eid = m.eid
		JOIN history_entities e ON e.id = h.eid
		ORDER BY e.entity_id, h.rowid`, window.Milliseconds())
}

// latest runs a query that returns the newest rows of entities, ordered by
// entity and rowid, and keeps the last row of each entity (two rows can
// share the newest ts).
func (db *DB) latest(ctx context.Context, query string, args ...any) ([]HistoryState, error) {
	rows, err := db.historyRows(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	out := rows[:0]
	for _, r := range rows {
		if n := len(out); n > 0 && out[n-1].EntityID == r.EntityID {
			out[n-1] = r
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// HistoryQuery selects history_states rows: ts in [From, To), after the
// position (AfterTS, AfterSeq), oldest first.
type HistoryQuery struct {
	EntityIDs []string
	From, To  time.Time
	AfterTS   int64 // Unix ms of the last row of the previous page, or 0
	AfterSeq  int64
	Limit     int
}

// HistoryStates returns the rows q selects.
func (db *DB) HistoryStates(ctx context.Context, q HistoryQuery) ([]HistoryState, error) {
	ids, err := json.Marshal(q.EntityIDs)
	if err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	return db.historyRows(ctx, `
		SELECT h.rowid, e.entity_id, h.ts, h.state, h.attrs FROM history_states h
		JOIN history_entities e ON e.id = h.eid
		WHERE h.eid IN (SELECT id FROM history_entities WHERE entity_id IN (SELECT value FROM json_each(?1)))
		  AND h.ts >= ?2 AND h.ts < ?3 AND (h.ts > ?4 OR (h.ts = ?4 AND h.rowid > ?5))
		ORDER BY h.ts, h.rowid LIMIT ?6`,
		string(ids), q.From.UnixMilli(), q.To.UnixMilli(), q.AfterTS, q.AfterSeq, q.Limit)
}

// HistoryBefore returns, for each entity that has one, the newest row in
// [since, t): the state an entity was in when a history range starts.
func (db *DB) HistoryBefore(ctx context.Context, entityIDs []string, t, since time.Time) ([]HistoryState, error) {
	ids, err := json.Marshal(entityIDs)
	if err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	return db.latest(ctx, `
		WITH m AS (
			SELECT eid, max(ts) AS ts FROM history_states
			WHERE ts >= ?3 AND ts < ?2
			  AND eid IN (SELECT id FROM history_entities WHERE entity_id IN (SELECT value FROM json_each(?1)))
			GROUP BY eid)
		SELECT h.rowid, e.entity_id, h.ts, h.state, h.attrs FROM m
		JOIN history_states h ON h.ts = m.ts AND h.eid = m.eid
		JOIN history_entities e ON e.id = h.eid
		ORDER BY e.entity_id, h.rowid`,
		string(ids), t.UnixMilli(), since.UnixMilli())
}

func (db *DB) historyRows(ctx context.Context, query string, args ...any) ([]HistoryState, error) {
	rows, err := db.sql.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []HistoryState{}
	for rows.Next() {
		var (
			s     HistoryState
			ts    int64
			state string
			attrs sql.NullString
		)
		if err := rows.Scan(&s.Seq, &s.EntityID, &ts, &state, &attrs); err != nil {
			return nil, fmt.Errorf("reading history: %w", err)
		}
		s.At, s.State = time.UnixMilli(ts).UTC(), json.RawMessage(state)
		if attrs.Valid {
			s.Attrs = json.RawMessage(attrs.String)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading history: %w", err)
	}
	return out, nil
}

// LogbookQuery selects history_events rows, newest first. Empty fields
// don't filter. Area entities and devices are OR'ed: an event matches if
// its entity is in AreaEntityIDs, or it has no entity and its device is in
// AreaDeviceIDs.
type LogbookQuery struct {
	From, To      time.Time // zero: open
	EntityID      string
	DeviceID      string
	Area          bool // filter by the two lists below
	AreaEntityIDs []string
	AreaDeviceIDs []string
	BeforeID      int64 // the last ID of the previous page, or 0
	Limit         int
}

// Logbook returns the rows q selects.
func (db *DB) Logbook(ctx context.Context, q LogbookQuery) ([]HistoryEvent, error) {
	from, to, before := int64(0), int64(math.MaxInt64), int64(math.MaxInt64)
	if !q.From.IsZero() {
		from = q.From.UnixMilli()
	}
	if !q.To.IsZero() {
		to = q.To.UnixMilli()
	}
	if q.BeforeID > 0 {
		before = q.BeforeID
	}
	var areaEntities, areaDevices any
	if q.Area {
		e, _ := json.Marshal(append([]string{}, q.AreaEntityIDs...))
		d, _ := json.Marshal(append([]string{}, q.AreaDeviceIDs...))
		areaEntities, areaDevices = string(e), string(d)
	}
	rows, err := db.sql.QueryContext(ctx, `
		SELECT id, ts, kind, entity_id, device_id, data FROM history_events
		WHERE id < ?1 AND ts >= ?2 AND ts < ?3
		  AND (?4 IS NULL OR entity_id = ?4)
		  AND (?5 IS NULL OR device_id = ?5)
		  AND (?6 IS NULL OR entity_id IN (SELECT value FROM json_each(?6))
		       OR (entity_id IS NULL AND device_id IN (SELECT value FROM json_each(?7))))
		ORDER BY id DESC LIMIT ?8`,
		before, from, to, nullString(q.EntityID), nullString(q.DeviceID), areaEntities, areaDevices, q.Limit)
	if err != nil {
		return nil, fmt.Errorf("reading logbook: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := []HistoryEvent{}
	for rows.Next() {
		var (
			e                  HistoryEvent
			ts                 int64
			entityID, deviceID sql.NullString
			data               string
		)
		if err := rows.Scan(&e.ID, &ts, &e.Kind, &entityID, &deviceID, &data); err != nil {
			return nil, fmt.Errorf("reading logbook: %w", err)
		}
		e.At, e.EntityID, e.DeviceID, e.Data = time.UnixMilli(ts).UTC(), entityID.String, deviceID.String, json.RawMessage(data)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reading logbook: %w", err)
	}
	return out, nil
}

func nullString(s string) any {
	if s == "" {
		return nil
	}
	return s
}

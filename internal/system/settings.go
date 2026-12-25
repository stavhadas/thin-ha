// Settings (FR-72, FR-05): the Settings document of api/openapi.yaml, kept
// as one stored value per top-level section.

package system

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"net/url"
	"regexp"
	"sync"
	"time"
)

// Store keeps settings as JSON values (internal/store).
type Store interface {
	Setting(ctx context.Context, key string) (json.RawMessage, bool, error)
	PutSetting(ctx context.Context, key string, value json.RawMessage) error
}

// settingsPrefix + a top-level Settings key is the key a section is stored
// under. The supervisor reads "settings.zigbee" (supervisor.KeyZigbee).
const settingsPrefix = "settings."

// Settings is the Settings schema of api/openapi.yaml (FR-72, FR-05).
type Settings struct {
	Location Location        `json:"location"`
	Timezone string          `json:"timezone"`
	Units    string          `json:"units"`
	History  HistorySettings `json:"history"`
	Backup   BackupSettings  `json:"backup"`
	Update   UpdateSettings  `json:"update"`
	Network  NetworkSettings `json:"network"`
	Zigbee   ZigbeeSettings  `json:"zigbee"`
	Remote   RemoteSettings  `json:"remote"`
}

// Location is where the home is, for sun times.
type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

// HistorySettings is how long history is kept.
type HistorySettings struct {
	RetentionDays int `json:"retention_days"`
}

// BackupSettings is the backup schedule.
type BackupSettings struct {
	Schedule       string `json:"schedule"`
	Time           string `json:"time,omitempty"`
	Keep           int    `json:"keep"`
	IncludeHistory bool   `json:"include_history"`
}

// UpdateSettings is the update channel.
type UpdateSettings struct {
	Channel      string `json:"channel"`
	CheckEnabled bool   `json:"check_enabled"`
	IndexBaseURL string `json:"index_base_url,omitempty"`
}

// NetworkSettings is how the UI is served.
type NetworkSettings struct {
	HTTPEnabled bool `json:"http_enabled"`
}

// ZigbeeSettings is the Zigbee section.
type ZigbeeSettings struct {
	Availability Availability `json:"availability"`
}

// RemoteSettings are the rules for remote access (FR-67). Whether it is on
// isn't here: that changes only through its own API (decision 0017).
type RemoteSettings struct {
	AllowAdmin bool `json:"allow_admin"`
}

// Availability is when a silent device is marked offline (FR-05).
type Availability struct {
	MainsTimeoutMin int `json:"mains_timeout_min"`
	BatteryTimeoutH int `json:"battery_timeout_h"`
}

// DefaultSettings are the settings of a new hub.
func DefaultSettings() Settings {
	return Settings{
		Timezone: "UTC",
		Units:    "metric",
		History:  HistorySettings{RetentionDays: 7},
		Backup:   BackupSettings{Schedule: "daily", Time: "03:00", Keep: 7},
		Update:   UpdateSettings{Channel: "stable", CheckEnabled: true},
		Network:  NetworkSettings{HTTPEnabled: false},
		Zigbee:   ZigbeeSettings{Availability: Availability{MainsTimeoutMin: 10, BatteryTimeoutH: 25}},
		Remote:   RemoteSettings{AllowAdmin: true},
	}
}

// ETag is the settings' version (contracts.md §2.7).
func (s Settings) ETag() string {
	b, _ := json.Marshal(s)
	h := fnv.New64a()
	_, _ = h.Write(b)
	return fmt.Sprintf(`"%016x"`, h.Sum64())
}

// sections returns the settings as top-level key → JSON value.
func (s Settings) sections() map[string]json.RawMessage {
	b, _ := json.Marshal(s)
	var m map[string]json.RawMessage
	_ = json.Unmarshal(b, &m)
	return m
}

// ErrConflict is returned by Update when ifMatch isn't the current ETag.
var ErrConflict = errors.New("settings changed")

// FieldError is an invalid patch: Path is a JSON pointer into Settings.
type FieldError struct {
	Path, Code, Message string
}

func (e *FieldError) Error() string { return e.Message }

func invalid(path, code, format string, args ...any) *FieldError {
	return &FieldError{Path: path, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Manager reads and changes the settings. It is safe for concurrent use.
type Manager struct {
	store    Store
	onChange func(section string)
	mu       sync.Mutex
}

// NewManager returns a manager over store. onChange, if not nil, is called
// with each top-level section an Update changed (e.g. "zigbee").
func NewManager(store Store, onChange func(section string)) *Manager {
	return &Manager{store: store, onChange: onChange}
}

// Get returns the current settings: the stored sections over the defaults.
// A stored section that no longer decodes is replaced by its defaults.
func (m *Manager) Get(ctx context.Context) (Settings, error) {
	cur := DefaultSettings()
	for key := range cur.sections() {
		v, ok, err := m.store.Setting(ctx, settingsPrefix+key)
		if err != nil {
			return Settings{}, err
		}
		if ok {
			_ = decodeSection(&cur, key, v)
		}
	}
	return cur, nil
}

// decodeSection decodes one stored section into s, keeping the defaults of
// fields it doesn't have.
func decodeSection(s *Settings, key string, v json.RawMessage) error {
	b, err := json.Marshal(map[string]json.RawMessage{key: v})
	if err != nil {
		return err
	}
	next := *s
	if err := json.Unmarshal(b, &next); err != nil {
		return err
	}
	*s = next
	return nil
}

// Update applies a JSON merge patch (RFC 7396). A non-empty ifMatch must be
// the current ETag (ErrConflict). An invalid patch returns a *FieldError. A
// removed (null) key goes back to its default.
func (m *Manager) Update(ctx context.Context, patch json.RawMessage, ifMatch string) (Settings, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur, err := m.Get(ctx)
	if err != nil {
		return Settings{}, err
	}
	if ifMatch != "" && ifMatch != cur.ETag() {
		return Settings{}, ErrConflict
	}
	var p map[string]any
	if err := json.Unmarshal(patch, &p); err != nil || p == nil {
		return Settings{}, invalid("", "type", "the body must be a JSON object")
	}
	var doc map[string]any
	b, _ := json.Marshal(cur)
	_ = json.Unmarshal(b, &doc)
	merged, _ := json.Marshal(mergePatch(doc, p))

	next := DefaultSettings()
	dec := json.NewDecoder(bytes.NewReader(merged))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&next); err != nil {
		return Settings{}, decodeError(err)
	}
	if err := next.validate(); err != nil {
		return Settings{}, err
	}

	old, now := cur.sections(), next.sections()
	var changed []string
	for key, v := range now {
		if !bytes.Equal(old[key], v) {
			if err := m.store.PutSetting(ctx, settingsPrefix+key, v); err != nil {
				return Settings{}, err
			}
			changed = append(changed, key)
		}
	}
	if m.onChange != nil {
		for _, key := range changed {
			m.onChange(key)
		}
	}
	return next, nil
}

// mergePatch applies an RFC 7396 merge patch to doc.
func mergePatch(doc, patch map[string]any) map[string]any {
	if doc == nil {
		doc = map[string]any{}
	}
	for k, v := range patch {
		switch v := v.(type) {
		case nil:
			delete(doc, k)
		case map[string]any:
			sub, _ := doc[k].(map[string]any)
			doc[k] = mergePatch(sub, v)
		default:
			doc[k] = v
		}
	}
	return doc
}

func decodeError(err error) error {
	var te *json.UnmarshalTypeError
	if errors.As(err, &te) {
		return invalid("/"+slashPath(te.Field), "type", "%s must be a %s", te.Field, te.Type.Kind())
	}
	// "json: unknown field \"x\""
	return invalid("", "unknown_field", "%s", err.Error())
}

func slashPath(field string) string {
	b := []byte(field)
	for i, c := range b {
		if c == '.' {
			b[i] = '/'
		}
	}
	return string(b)
}

var timeOfDay = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

func (s Settings) validate() error {
	inRange := func(path string, v, lo, hi float64) error {
		if v < lo || v > hi {
			return invalid(path, "range", "%s must be between %g and %g", path, lo, hi)
		}
		return nil
	}
	oneOf := func(path, v string, allowed ...string) error {
		for _, a := range allowed {
			if v == a {
				return nil
			}
		}
		return invalid(path, "enum", "%s must be one of %v", path, allowed)
	}
	checks := []func() error{
		func() error { return inRange("/location/latitude", s.Location.Latitude, -90, 90) },
		func() error { return inRange("/location/longitude", s.Location.Longitude, -180, 180) },
		func() error {
			if _, err := time.LoadLocation(s.Timezone); err != nil || s.Timezone == "" || s.Timezone == "Local" {
				return invalid("/timezone", "format", "unknown timezone %q", s.Timezone)
			}
			return nil
		},
		func() error { return oneOf("/units", s.Units, "metric", "imperial") },
		func() error { return inRange("/history/retention_days", float64(s.History.RetentionDays), 1, 30) },
		func() error { return oneOf("/backup/schedule", s.Backup.Schedule, "daily", "weekly", "off") },
		func() error {
			if s.Backup.Time != "" && !timeOfDay.MatchString(s.Backup.Time) {
				return invalid("/backup/time", "format", "backup time must be HH:MM")
			}
			return nil
		},
		func() error { return inRange("/backup/keep", float64(s.Backup.Keep), 1, 30) },
		func() error { return oneOf("/update/channel", s.Update.Channel, "stable", "beta") },
		func() error {
			if s.Update.IndexBaseURL == "" {
				return nil
			}
			if u, err := url.Parse(s.Update.IndexBaseURL); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
				return invalid("/update/index_base_url", "format", "index_base_url must be an http(s) URL")
			}
			return nil
		},
		func() error {
			return inRange("/zigbee/availability/mains_timeout_min", float64(s.Zigbee.Availability.MainsTimeoutMin), 1, 1440)
		},
		func() error {
			return inRange("/zigbee/availability/battery_timeout_h", float64(s.Zigbee.Availability.BatteryTimeoutH), 1, 168)
		},
	}
	for _, c := range checks {
		if err := c(); err != nil {
			return err
		}
	}
	return nil
}

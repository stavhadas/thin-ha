package system

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
)

type memStore struct {
	mu   sync.Mutex
	m    map[string]json.RawMessage
	fail error
	puts int
}

func (s *memStore) Setting(_ context.Context, k string) (json.RawMessage, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[k]
	return v, ok, s.fail
}

func (s *memStore) PutSetting(_ context.Context, k string, v json.RawMessage) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.puts++
	s.m[k] = v
	return s.fail
}

func newManager() (*Manager, *memStore, *[]string) {
	st := &memStore{m: map[string]json.RawMessage{}}
	var changed []string
	return NewManager(st, func(section string) { changed = append(changed, section) }), st, &changed
}

func TestGetDefaultsAndStored(t *testing.T) {
	ctx := context.Background()
	m, st, _ := newManager()
	got, err := m.Get(ctx)
	if err != nil || got != DefaultSettings() {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	if err := DefaultSettings().validate(); err != nil {
		t.Fatalf("defaults invalid: %v", err)
	}
	// A partial section keeps the other fields' defaults; a broken one is ignored.
	st.m["settings.zigbee"] = json.RawMessage(`{"availability":{"mains_timeout_min":3}}`)
	st.m["settings.history"] = json.RawMessage(`"x"`)
	got, err = m.Get(ctx)
	if err != nil || got.Zigbee.Availability != (Availability{3, 25}) || got.History.RetentionDays != 7 {
		t.Fatalf("stored = %+v, %v", got, err)
	}
	st.fail = errors.New("db down")
	if _, err := m.Get(ctx); err == nil {
		t.Fatal("store error hidden")
	}
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	m, st, changed := newManager()
	etag := DefaultSettings().ETag()

	got, err := m.Update(ctx, json.RawMessage(`{"zigbee":{"availability":{"mains_timeout_min":5}},"units":"imperial"}`), etag)
	if err != nil || got.Zigbee.Availability != (Availability{5, 25}) || got.Units != "imperial" || got.ETag() == etag {
		t.Fatalf("update = %+v, %v", got, err)
	}
	if len(*changed) != 2 || st.puts != 2 {
		t.Fatalf("changed = %v, puts = %d", *changed, st.puts)
	}
	if again, _ := m.Get(ctx); again != got {
		t.Fatalf("stored = %+v", again)
	}

	// Stale ETag.
	if _, err := m.Update(ctx, json.RawMessage(`{"units":"metric"}`), etag); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale etag: %v", err)
	}
	// Same values: nothing written, nothing changed.
	*changed = nil
	if _, err := m.Update(ctx, json.RawMessage(`{"units":"imperial"}`), ""); err != nil || len(*changed) != 0 {
		t.Fatalf("no-op = %v, %v", *changed, err)
	}
	// null resets a section to its defaults.
	got, err = m.Update(ctx, json.RawMessage(`{"zigbee":null}`), "")
	if err != nil || got.Zigbee != DefaultSettings().Zigbee || len(*changed) != 1 || (*changed)[0] != "zigbee" {
		t.Fatalf("reset = %+v, %v, %v", got, *changed, err)
	}
	// Optional fields can be set.
	got, err = m.Update(ctx, json.RawMessage(`{"update":{"index_base_url":"https://example.com/i"},"backup":{"time":"06:15"}}`), "")
	if err != nil || got.Update.IndexBaseURL != "https://example.com/i" || got.Backup.Time != "06:15" {
		t.Fatalf("optional = %+v, %v", got, err)
	}

	st.fail = errors.New("db down")
	if _, err := m.Update(ctx, json.RawMessage(`{"units":"metric"}`), ""); err == nil {
		t.Fatal("store error hidden")
	}
}

func TestUpdateInvalid(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ patch, path string }{
		{`[]`, ""},
		{`null`, ""},
		{`{"colour":"red"}`, ""},
		{`{"zigbee":{"availability":{"mains":1}}}`, ""},
		{`{"zigbee":{"availability":{"mains_timeout_min":0}}}`, "/zigbee/availability/mains_timeout_min"},
		{`{"zigbee":{"availability":{"battery_timeout_h":169}}}`, "/zigbee/availability/battery_timeout_h"},
		{`{"zigbee":{"availability":{"mains_timeout_min":1.5}}}`, "/zigbee/availability/mains_timeout_min"},
		{`{"zigbee":{"availability":"x"}}`, "/zigbee/availability"},
		{`{"location":{"latitude":91}}`, "/location/latitude"},
		{`{"location":{"longitude":-181}}`, "/location/longitude"},
		{`{"timezone":"Mars/Base"}`, "/timezone"},
		{`{"timezone":"Local"}`, "/timezone"},
		{`{"units":"furlongs"}`, "/units"},
		{`{"history":{"retention_days":31}}`, "/history/retention_days"},
		{`{"backup":{"schedule":"hourly"}}`, "/backup/schedule"},
		{`{"backup":{"time":"24:00"}}`, "/backup/time"},
		{`{"backup":{"keep":0}}`, "/backup/keep"},
		{`{"update":{"channel":"nightly"}}`, "/update/channel"},
		{`{"update":{"index_base_url":"ftp://x"}}`, "/update/index_base_url"},
		{`{"network":{"http_enabled":"yes"}}`, "/network/http_enabled"},
	} {
		m, st, changed := newManager()
		_, err := m.Update(ctx, json.RawMessage(tc.patch), "")
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Path != tc.path || fe.Error() == "" {
			t.Errorf("%s: err = %v (%+v)", tc.patch, err, fe)
		}
		if st.puts != 0 || len(*changed) != 0 {
			t.Errorf("%s: written", tc.patch)
		}
	}
}

func TestUpdateWithoutCallback(t *testing.T) {
	m := NewManager(&memStore{m: map[string]json.RawMessage{}}, nil)
	if _, err := m.Update(context.Background(), json.RawMessage(`{"units":"imperial"}`), ""); err != nil {
		t.Fatal(err)
	}
}

package registry

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/store"
	"github.com/stavhadas/thin-ha/migrations"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

const ieee = "0x00124b0000000001"

func openDB(t *testing.T, path string) *store.DB {
	t.Helper()
	db, err := store.Open(context.Background(), path, migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func switchSpec() DeviceSpec {
	return DeviceSpec{
		ID: ieee, Manufacturer: "_TZ3000_18ejxno0", Model: "TS0012", Firmware: "1.0", PowerSource: "battery",
		Entities: []EntitySpec{
			{Domain: "switch", Key: "switch_left", Property: "state_left", Label: "Left"},
			{Domain: "switch", Key: "switch_right", Property: "state_right", Label: "Right"},
		},
	}
}

func TestSyncCreatesAndPersists(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "r.db")
	r, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	ch, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()})
	if err != nil || !slices.Equal(ch.Added, []string{ieee}) {
		t.Fatalf("sync = %v, %v", ch, err)
	}
	d, ok := r.Device(ieee)
	if !ok || d.Name != "_TZ3000_18ejxno0 TS0012" || d.Status != StatusReady || d.PowerSource != "battery" {
		t.Fatalf("device = %+v", d)
	}
	e, ok := r.Entity("switch." + ieee + "_switch_left")
	if !ok || e.Name != "_TZ3000_18ejxno0 TS0012 Left" || string(e.Capabilities) != "{}" {
		t.Fatalf("entity = %+v", e)
	}
	if ids := r.EntityIDs(ieee); len(ids) != 2 {
		t.Fatalf("entity ids = %v", ids)
	}

	// The same list again changes nothing.
	ch, err = r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()})
	if err != nil || !ch.Empty() {
		t.Fatalf("second sync = %v, %v", ch, err)
	}

	// A second registry over a fresh connection sees the same data.
	r2, err := Open(ctx, openDB(t, path))
	if err != nil {
		t.Fatal(err)
	}
	if len(r2.Devices()) != 1 || len(r2.Entities()) != 2 || len(r2.Areas()) != 0 {
		t.Fatalf("reloaded = %v %v", r2.Devices(), r2.Entities())
	}
}

func TestSyncUpdatesMissingAndRemoved(t *testing.T) {
	ctx := context.Background()
	r, err := Open(ctx, openDB(t, filepath.Join(t.TempDir(), "r.db")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()}); err != nil {
		t.Fatal(err)
	}

	// Firmware update: one entity goes away, one appears with capabilities.
	s := switchSpec()
	s.Firmware = "2.0"
	s.Entities = []EntitySpec{
		s.Entities[0],
		{Domain: "light", Key: "light", Property: "state", Capabilities: json.RawMessage(`{"supported_color_modes":["brightness"]}`)},
	}
	ch, err := r.Sync(ctx, "zigbee", []DeviceSpec{s})
	if err != nil || !slices.Equal(ch.Updated, []string{ieee}) {
		t.Fatalf("sync = %v, %v", ch, err)
	}
	if e, _ := r.Entity("switch." + ieee + "_switch_right"); !e.Missing {
		t.Fatalf("right should be missing: %+v", e)
	}
	if e, ok := r.Entity("light." + ieee + "_light"); !ok || e.Name != "_TZ3000_18ejxno0 TS0012" {
		t.Fatalf("light = %+v", e)
	}
	if d, _ := r.Device(ieee); d.Firmware != "2.0" {
		t.Fatalf("firmware = %q", d.Firmware)
	}

	// Gone from the list: removed, but kept. Other adapters are untouched.
	ch, err = r.Sync(ctx, "zigbee", nil)
	if err != nil || !slices.Equal(ch.Removed, []string{ieee}) {
		t.Fatalf("sync = %v, %v", ch, err)
	}
	if d, _ := r.Device(ieee); d.Status != StatusRemoved {
		t.Fatalf("status = %q", d.Status)
	}
	if ch, _ := r.Sync(ctx, "zigbee", nil); !ch.Empty() {
		t.Fatalf("removed twice: %v", ch)
	}
	if ch, _ := r.Sync(ctx, "other", nil); !ch.Empty() {
		t.Fatalf("other adapter: %v", ch)
	}
}

func TestAreaResolution(t *testing.T) {
	ctx := context.Background()
	r, err := Open(ctx, openDB(t, filepath.Join(t.TempDir(), "r.db")))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Sync(ctx, "zigbee", []DeviceSpec{switchSpec()}); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	d := r.devices[ieee]
	d.AreaID = "area_x"
	r.devices[ieee] = d
	r.mu.Unlock()
	for _, e := range r.Entities() {
		if e.AreaID != "area_x" {
			t.Fatalf("entity %s area = %q", e.ID, e.AreaID)
		}
	}
	if _, ok := r.Entity("switch.nope"); ok {
		t.Fatal("unknown entity found")
	}
}

func TestNames(t *testing.T) {
	if got := defaultDeviceName(DeviceSpec{ID: ieee}); got != ieee {
		t.Fatalf("name = %q", got)
	}
	if got := defaultDeviceName(DeviceSpec{ID: ieee, Name: "Kitchen"}); got != "Kitchen" {
		t.Fatalf("name = %q", got)
	}
	long := string(make([]rune, 150))
	if got := []rune(truncate(long)); len(got) != 100 {
		t.Fatalf("len = %d", len(got))
	}
	if got := NormalizeKey("State-Left"); got != "state_left" {
		t.Fatalf("key = %q", got)
	}
	if got := EntityID("switch", ieee, "switch_left"); got != "switch."+ieee+"_switch_left" {
		t.Fatalf("id = %q", got)
	}
}

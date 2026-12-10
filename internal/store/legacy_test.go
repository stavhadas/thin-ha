package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTakeLegacyFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automations.json")
	if data, err := TakeLegacyFile(path); data != nil || err != nil {
		t.Fatalf("missing = %q, %v", data, err)
	}
	if err := os.WriteFile(path, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, err := TakeLegacyFile(path); string(data) != `[]` || err != nil {
		t.Fatalf("take = %q, %v", data, err)
	}
	if _, err := os.Stat(path + ".imported"); err != nil {
		t.Fatal(err)
	}
	if data, err := TakeLegacyFile(path); data != nil || err != nil {
		t.Fatalf("second take = %q, %v", data, err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := TakeLegacyFile(path); err == nil {
		t.Fatal("a directory was taken")
	}
}

package version

import (
	"runtime"
	"testing"
)

func TestString(t *testing.T) {
	tests := []struct {
		name, version, commit, want string
	}{
		{"dev build with commit", "0.0.0-dev", "a1b2c3d", "0.0.0-dev+a1b2c3d"},
		{"dev build without commit", "0.0.0-dev", "unknown", "0.0.0-dev"},
		{"release", "1.4.0", "a1b2c3d", "1.4.0"},
		{"release candidate", "1.5.0-rc.2", "a1b2c3d", "1.5.0-rc.2"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setVersion(t, tt.version, tt.commit)
			if got := String(); got != tt.want {
				t.Errorf("String() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLong(t *testing.T) {
	setVersion(t, "1.4.0", "a1b2c3d")
	want := "thin-ha 1.4.0 (commit a1b2c3d, " + runtime.Version() + ")"
	if got := Long(); got != want {
		t.Errorf("Long() = %q, want %q", got, want)
	}
}

func setVersion(t *testing.T, v, c string) {
	t.Helper()
	oldV, oldC := Version, Commit
	Version, Commit = v, c
	t.Cleanup(func() { Version, Commit = oldV, oldC })
}

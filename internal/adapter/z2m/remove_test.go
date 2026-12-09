package z2m

import (
	"context"
	"errors"
	"testing"

	"github.com/stavhadas/thin-ha/internal/adapter"
)

func TestRemoveDevice(t *testing.T) {
	r := start(t, "one-light")
	r.ready(t)
	r.wait(t, func() bool { return len(r.a.Devices()) == 1 })
	const bulb = "0x00124b0000000001"
	ctx := context.Background()

	if err := r.a.RemoveDevice(ctx, "0x00124b00000000ff", false); !errors.Is(err, adapter.ErrRejected) {
		t.Fatalf("unknown = %v", err)
	}
	if err := r.sim.SetAvailable(bulb, false); err != nil {
		t.Fatal(err)
	}
	if err := r.a.RemoveDevice(ctx, bulb, false); !errors.Is(err, adapter.ErrRejected) {
		t.Fatalf("offline without force = %v", err)
	}
	if err := r.a.RemoveDevice(ctx, bulb, true); err != nil {
		t.Fatal(err)
	}
	r.wait(t, func() bool { return len(r.a.Devices()) == 0 })
}

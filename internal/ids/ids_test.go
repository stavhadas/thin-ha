package ids

import (
	"regexp"
	"testing"
	"time"
)

func TestNew(t *testing.T) {
	re := regexp.MustCompile(`^area_[0-9A-HJKMNP-TV-Z]{26}$`)
	t0 := time.UnixMilli(1_700_000_000_000)
	a, b := New("area_", t0), New("area_", t0.Add(time.Millisecond))
	if !re.MatchString(a) || !re.MatchString(b) {
		t.Fatalf("ids = %s %s", a, b)
	}
	if a[:15] >= b[:15] {
		t.Fatalf("not time-ordered: %s %s", a, b)
	}
	if x, y := New("x_", t0), New("x_", t0); x == y {
		t.Fatal("no randomness")
	}
	// The time part of a known ULID (oklog/ulid's test vector: 1469918176385 ms = 01ARYZ6S41).
	if got := New("", time.UnixMilli(1469918176385))[:10]; got != "01ARYZ6S41" {
		t.Fatalf("time part = %s", got)
	}
}

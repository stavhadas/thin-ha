package clock

import (
	"testing"
	"time"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

var start = time.Date(2027, 3, 28, 1, 30, 0, 0, time.UTC)

func TestFakeNowAndAdvance(t *testing.T) {
	c := NewFake(start)
	c.Advance(90 * time.Second)
	if got, want := c.Now(), start.Add(90*time.Second); !got.Equal(want) {
		t.Fatalf("Now() = %v, want %v", got, want)
	}
}

func TestFakeAfterFiresOnlyWhenDue(t *testing.T) {
	c := NewFake(start)
	ch := c.After(time.Minute)

	c.Advance(59 * time.Second)
	select {
	case <-ch:
		t.Fatal("fired before it was due")
	default:
	}

	c.Advance(time.Second)
	select {
	case got := <-ch:
		if want := start.Add(time.Minute); !got.Equal(want) {
			t.Fatalf("fired with %v, want %v", got, want)
		}
	default:
		t.Fatal("did not fire when due")
	}
}

func TestFakeAfterFuncOrderAndChaining(t *testing.T) {
	c := NewFake(start)
	var order []string
	c.AfterFunc(2*time.Second, func() { order = append(order, "b") })
	c.AfterFunc(time.Second, func() {
		order = append(order, "a")
		// Scheduled from inside a callback; still within the advanced window.
		c.AfterFunc(2*time.Second, func() { order = append(order, "c") })
	})
	c.AfterFunc(2*time.Second, func() { order = append(order, "b2") })

	c.Advance(5 * time.Second)

	want := []string{"a", "b", "b2", "c"}
	if len(order) != len(want) {
		t.Fatalf("order = %v, want %v", order, want)
	}
	for i := range want {
		if order[i] != want[i] {
			t.Fatalf("order = %v, want %v", order, want)
		}
	}
	if c.Pending() != 0 {
		t.Fatalf("Pending() = %d, want 0", c.Pending())
	}
}

func TestFakeCallbackSeesItsOwnTime(t *testing.T) {
	c := NewFake(start)
	var seen time.Time
	c.AfterFunc(3*time.Second, func() { seen = c.Now() })
	c.Advance(10 * time.Second)
	if want := start.Add(3 * time.Second); !seen.Equal(want) {
		t.Fatalf("callback saw %v, want %v", seen, want)
	}
}

func TestFakeStop(t *testing.T) {
	c := NewFake(start)
	fired := false
	tm := c.AfterFunc(time.Second, func() { fired = true })

	if !tm.Stop() {
		t.Fatal("Stop() = false on a pending timer")
	}
	if tm.Stop() {
		t.Fatal("Stop() = true on a stopped timer")
	}
	c.Advance(time.Minute)
	if fired {
		t.Fatal("stopped timer fired")
	}
}

func TestRealClock(t *testing.T) {
	var c Clock = Real{}
	if c.Now().IsZero() {
		t.Fatal("Real.Now() is zero")
	}
	<-c.After(time.Millisecond)
	done := make(chan struct{})
	c.AfterFunc(time.Millisecond, func() { close(done) })
	<-done
	if c.AfterFunc(time.Hour, func() {}).Stop() != true {
		t.Fatal("Stop() on a pending real timer = false")
	}
}

func TestFakeJump(t *testing.T) {
	start := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	f := NewFake(start)
	fired := false
	f.AfterFunc(time.Hour, func() { fired = true })
	f.Jump(2 * time.Hour)
	if fired || !f.Now().Equal(start.Add(2*time.Hour)) {
		t.Fatalf("jump fired=%v now=%v", fired, f.Now())
	}
	f.Advance(59 * time.Minute)
	if fired {
		t.Fatal("a jump doesn't shorten a timer")
	}
	f.Advance(time.Minute)
	if !fired {
		t.Fatal("the timer fires after its remaining time")
	}
}

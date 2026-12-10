package clock

import (
	"sync"
	"time"
)

// Fake is a Clock that only moves when Advance is called. Timers fire in
// time order, in the goroutine that calls Advance; a timer that schedules
// another timer within the advanced window sees it fire in the same call.
type Fake struct {
	mu      sync.Mutex // guards now, waiters and seq
	now     time.Time
	waiters []*fakeWaiter
	seq     int
}

type fakeWaiter struct {
	clock *Fake
	at    time.Time
	seq   int // creation order; breaks ties between equal times
	ch    chan time.Time
	fn    func()
}

// NewFake returns a Fake clock set to start.
func NewFake(start time.Time) *Fake {
	return &Fake{now: start}
}

// Now returns the fake current time.
func (f *Fake) Now() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

// After returns a channel that receives the fake time once d has passed.
func (f *Fake) After(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	f.add(d, ch, nil)
	return ch
}

// AfterFunc calls fn once d has passed. Unlike the real clock, fn runs in
// the goroutine that calls Advance, which keeps tests deterministic.
func (f *Fake) AfterFunc(d time.Duration, fn func()) Timer {
	return f.add(d, nil, fn)
}

// Advance moves the clock forward by d and fires every timer that falls due,
// in time order.
func (f *Fake) Advance(d time.Duration) {
	f.mu.Lock()
	target := f.now.Add(d)
	for {
		w := f.popDue(target)
		if w == nil {
			break
		}
		f.now = w.at
		f.mu.Unlock()
		if w.ch != nil {
			w.ch <- w.at
		} else {
			w.fn()
		}
		f.mu.Lock()
	}
	f.now = target
	f.mu.Unlock()
}

// Pending returns the number of timers that have not fired or been stopped.
func (f *Fake) Pending() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.waiters)
}

func (f *Fake) add(d time.Duration, ch chan time.Time, fn func()) *fakeWaiter {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.seq++
	w := &fakeWaiter{clock: f, at: f.now.Add(d), seq: f.seq, ch: ch, fn: fn}
	f.waiters = append(f.waiters, w)
	return w
}

// popDue removes and returns the earliest waiter due at or before target.
// The caller holds f.mu.
func (f *Fake) popDue(target time.Time) *fakeWaiter {
	best := -1
	for i, w := range f.waiters {
		if w.at.After(target) {
			continue
		}
		if best < 0 || w.at.Before(f.waiters[best].at) ||
			(w.at.Equal(f.waiters[best].at) && w.seq < f.waiters[best].seq) {
			best = i
		}
	}
	if best < 0 {
		return nil
	}
	w := f.waiters[best]
	f.waiters = append(f.waiters[:best], f.waiters[best+1:]...)
	return w
}

// Stop cancels the timer if it has not fired yet.
func (w *fakeWaiter) Stop() bool {
	f := w.clock
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, other := range f.waiters {
		if other == w {
			f.waiters = append(f.waiters[:i], f.waiters[i+1:]...)
			return true
		}
	}
	return false
}

// Jump moves the wall clock by d without firing timers, as when NTP sets
// the system clock. Pending timers keep their remaining time (real timers
// use the monotonic clock), so they fire d later in wall-clock terms.
func (f *Fake) Jump(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	for _, w := range f.waiters {
		w.at = w.at.Add(d)
	}
	f.mu.Unlock()
}

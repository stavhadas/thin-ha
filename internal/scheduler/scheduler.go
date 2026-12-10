// Package scheduler owns time, sun and delay timers, keeps pending timers across
// restarts and restores them at startup (FR-31, FR-36, FR-42).
//
// The next-fire functions are pure (NextDaily, NextSun, Restore); a
// Scheduler runs Jobs on the injected clock. Every minute it compares each
// job's wall-clock deadline with the clock, so a clock that jumps (NTP after
// boot, NFR-08) fires a passed job once, not once per missed day, and an
// early job waits for its time.
package scheduler

import (
	"sync"
	"time"

	"github.com/nathan-osman/go-sunrise"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/rules"
)

// Sun events.
const (
	Sunrise = "sunrise"
	Sunset  = "sunset"
)

// RestoreGrace is how late a saved deadline may be and still fire after a
// restart (rule-format §6.2).
const RestoreGrace = 5 * time.Minute

// resync is how often wall-clock deadlines are checked against the clock.
const resync = time.Minute

// NextDaily returns the first time after `after` when the local clock in loc
// shows at, on one of weekdays (all days if empty). In the hour skipped in
// spring it is the first valid minute after at; in the hour repeated in
// autumn it is the first of the two (rule-format §3.3).
func NextDaily(after time.Time, at rules.Clock, weekdays []time.Weekday, loc *time.Location) time.Time {
	local := after.In(loc)
	for day := 0; day < 8; day++ {
		y, m, d := local.Date()
		date := time.Date(y, m, d+day, 12, 0, 0, 0, loc) // noon: never in a DST gap
		if len(weekdays) > 0 && !contains(weekdays, date.Weekday()) {
			continue
		}
		if t := onDay(date, at, loc); t.After(after) {
			return t
		}
	}
	return time.Time{} // unreachable: some day within 8 matches
}

// onDay returns the first instant on date's local day whose wall clock is
// at or after at.
func onDay(date time.Time, at rules.Clock, loc *time.Location) time.Time {
	y, m, d := date.Date()
	want := at.Hour*60 + at.Minute
	// Start a few hours early in UTC terms and walk minutes: the first
	// instant that shows a wall time ≥ at on this day is the answer. This
	// handles both the gap and the repeated hour without special cases.
	t := time.Date(y, m, d, 0, 0, 0, 0, loc).Add(time.Duration(want-180) * time.Minute)
	for range 26 * 60 {
		l := t.In(loc)
		ly, lm, ld := l.Date()
		if ly == y && lm == m && ld == d && l.Hour()*60+l.Minute() >= want {
			return t.Truncate(time.Minute)
		}
		t = t.Add(time.Minute)
	}
	return time.Date(y, m, d, at.Hour, at.Minute, 0, 0, loc)
}

func contains(list []time.Weekday, d time.Weekday) bool {
	for _, x := range list {
		if x == d {
			return true
		}
	}
	return false
}

// SunTimes returns the sunrise and sunset of the local day of date at a
// place; ok is false on a day without one of them (polar day or night).
func SunTimes(date time.Time, lat, lon float64, loc *time.Location) (rise, set time.Time, ok bool) {
	y, m, d := date.In(loc).Date()
	rise, set = sunrise.SunriseSunset(lat, lon, y, m, d)
	if rise.IsZero() || set.IsZero() {
		return time.Time{}, time.Time{}, false
	}
	return rise, set, true
}

// NextSun returns the first sun event (plus offset) after `after`. Days
// without that event are skipped; ok is false if none comes within a year.
func NextSun(after time.Time, event string, offset time.Duration, lat, lon float64, loc *time.Location) (time.Time, bool) {
	local := after.In(loc)
	y, m, d := local.Date()
	for day := -1; day < 367; day++ {
		date := time.Date(y, m, d+day, 12, 0, 0, 0, loc)
		rise, set, ok := SunTimes(date, lat, lon, loc)
		if !ok {
			continue
		}
		t := rise
		if event == Sunset {
			t = set
		}
		if t = t.Add(offset); t.After(after) {
			return t, true
		}
	}
	return time.Time{}, false
}

// Restore applies rule-format §6.2 to a saved deadline: wait for it if it is
// still ahead, fire now if it passed at most RestoreGrace ago, else drop.
func Restore(now, deadline time.Time) (wait time.Duration, drop bool) {
	switch late := now.Sub(deadline); {
	case late <= 0:
		return -late, false
	case late <= RestoreGrace:
		return 0, false
	}
	return 0, true
}

// Next computes a job's next fire time after a moment; ok false means
// never (the job stays idle until Reset).
type Next func(after time.Time) (time.Time, bool)

// Daily is a Next for a time trigger; loc is read at every call, so a new
// timezone applies at the next Reset.
func Daily(at rules.Clock, weekdays []time.Weekday, loc func() *time.Location) Next {
	return func(after time.Time) (time.Time, bool) {
		return NextDaily(after, at, weekdays, loc()), true
	}
}

// Place is where the home is: the timezone and, for sun times, the
// coordinates (has is false until the location is set).
type Place struct {
	Loc      *time.Location
	Lat, Lon float64
	Has      bool
}

// Sun is a Next for a sun trigger at the place place() returns.
func Sun(event string, offset time.Duration, place func() Place) Next {
	return func(after time.Time) (time.Time, bool) {
		p := place()
		if !p.Has {
			return time.Time{}, false
		}
		return NextSun(after, event, offset, p.Lat, p.Lon, p.Loc)
	}
}

// Scheduler runs repeating jobs on a clock.
type Scheduler struct {
	clk clock.Clock

	mu     sync.Mutex
	jobs   map[*Job]struct{}
	ticker clock.Timer
	closed bool
}

// Job is a repeating call; Stop cancels it.
type Job struct {
	s    *Scheduler
	next Next
	fn   func(at time.Time)

	mu    sync.Mutex
	at    time.Time // the next fire time; zero when idle
	timer clock.Timer
}

// New returns a scheduler; Close stops it and every job.
func New(clk clock.Clock) *Scheduler {
	s := &Scheduler{clk: clk, jobs: map[*Job]struct{}{}}
	s.mu.Lock()
	s.ticker = clk.AfterFunc(resync, s.tick)
	s.mu.Unlock()
	return s
}

// Every runs fn at every time next returns, starting after now. fn gets the
// scheduled time and runs in its own goroutine.
func (s *Scheduler) Every(next Next, fn func(at time.Time)) *Job {
	j := &Job{s: s, next: next, fn: fn}
	s.mu.Lock()
	if !s.closed {
		s.jobs[j] = struct{}{}
	}
	s.mu.Unlock()
	j.arm(s.clk.Now())
	return j
}

// At returns a job's next fire time, or zero when it is idle.
func (j *Job) At() time.Time {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.at
}

// Reset recomputes the next fire time from now (after a timezone or
// location change).
func (j *Job) Reset() { j.arm(j.s.clk.Now()) }

// Stop cancels the job.
func (j *Job) Stop() {
	j.s.mu.Lock()
	delete(j.s.jobs, j)
	j.s.mu.Unlock()
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.timer != nil {
		j.timer.Stop()
	}
	j.timer, j.at = nil, time.Time{}
}

func (j *Job) arm(after time.Time) {
	t, ok := j.next(after)
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.timer != nil {
		j.timer.Stop()
		j.timer = nil
	}
	j.s.mu.Lock()
	_, live := j.s.jobs[j]
	j.s.mu.Unlock()
	if !ok || !live {
		j.at = time.Time{}
		return
	}
	j.at = t
	j.timer = j.s.clk.AfterFunc(t.Sub(j.s.clk.Now()), func() { j.fire(t) })
}

// fire runs the job if t is still its deadline and has come, then re-arms
// it from the later of t and now, so a jump forward fires once.
func (j *Job) fire(t time.Time) {
	now := j.s.clk.Now()
	j.mu.Lock()
	if j.at.IsZero() || !j.at.Equal(t) {
		j.mu.Unlock()
		return // reset, stopped or already fired
	}
	if now.Before(t) {
		j.mu.Unlock()
		j.arm(now) // the wall clock went back: wait again
		return
	}
	j.at = time.Time{} // claimed: a concurrent fire of t returns above
	j.mu.Unlock()
	j.arm(maxTime(t, now))
	j.fn(t)
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// tick checks every job's wall-clock deadline (see the package comment).
func (s *Scheduler) tick() {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	jobs := make([]*Job, 0, len(s.jobs))
	for j := range s.jobs {
		jobs = append(jobs, j)
	}
	s.ticker = s.clk.AfterFunc(resync, s.tick)
	s.mu.Unlock()
	now := s.clk.Now()
	for _, j := range jobs {
		if at := j.At(); !at.IsZero() && !now.Before(at) {
			j.fire(at) // passed while the clock jumped
		} else if !at.IsZero() {
			j.mu.Lock()
			if j.at.Equal(at) && j.timer != nil {
				j.timer.Stop()
				j.timer = s.clk.AfterFunc(at.Sub(now), func() { j.fire(at) })
			}
			j.mu.Unlock()
		}
	}
}

// Close stops the scheduler and every job.
func (s *Scheduler) Close() {
	s.mu.Lock()
	s.closed = true
	if s.ticker != nil {
		s.ticker.Stop()
	}
	jobs := s.jobs
	s.jobs = map[*Job]struct{}{}
	s.mu.Unlock()
	for j := range jobs {
		j.mu.Lock()
		if j.timer != nil {
			j.timer.Stop()
		}
		j.timer, j.at = nil, time.Time{}
		j.mu.Unlock()
	}
}

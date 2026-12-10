package scheduler

import (
	"sync"
	"testing"
	"time"
	_ "time/tzdata" // the DST tests need Europe/Berlin everywhere

	"go.uber.org/goleak"

	"github.com/stavhadas/thin-ha/internal/clock"
	"github.com/stavhadas/thin-ha/internal/rules"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

func berlin(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

func TestNextDaily(t *testing.T) {
	loc := berlin(t)
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02 15:04", s, loc)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	for name, tc := range map[string]struct {
		after time.Time
		at    rules.Clock
		days  []time.Weekday
		want  string // local wall time
		utc   string // the instant, to tell the repeated hour's two 02:30s apart
	}{
		"later today":        {at("2027-01-05 06:00"), rules.Clock{Hour: 7, Minute: 30}, nil, "2027-01-05 07:30 +0100", ""},
		"tomorrow":           {at("2027-01-05 08:00"), rules.Clock{Hour: 7, Minute: 30}, nil, "2027-01-06 07:30 +0100", ""},
		"exactly now":        {at("2027-01-05 07:30"), rules.Clock{Hour: 7, Minute: 30}, nil, "2027-01-06 07:30 +0100", ""},
		"weekdays":           {at("2027-01-08 08:00"), rules.Clock{Hour: 7}, []time.Weekday{time.Monday}, "2027-01-11 07:00 +0100", ""}, // Fri → Mon
		"spring gap":         {at("2027-03-28 00:00"), rules.Clock{Hour: 2, Minute: 30}, nil, "2027-03-28 03:00 +0200", ""},
		"after the gap":      {at("2027-03-28 03:10"), rules.Clock{Hour: 2, Minute: 30}, nil, "2027-03-29 02:30 +0200", ""},
		"autumn: first only": {at("2027-10-31 00:00"), rules.Clock{Hour: 2, Minute: 30}, nil, "2027-10-31 02:30 +0200", "2027-10-31 00:30"},
		"autumn: not twice":  {at("2027-10-31 02:31").Add(-time.Hour + time.Minute), rules.Clock{Hour: 2, Minute: 30}, nil, "2027-11-01 02:30 +0100", ""},
		"midnight":           {at("2027-01-05 23:59"), rules.Clock{}, nil, "2027-01-06 00:00 +0100", ""},
	} {
		got := NextDaily(tc.after, tc.at, tc.days, loc)
		if s := got.In(loc).Format("2006-01-02 15:04 -0700"); s != tc.want {
			t.Errorf("%s: %s, want %s", name, s, tc.want)
		}
		if tc.utc != "" && got.UTC().Format("2006-01-02 15:04") != tc.utc {
			t.Errorf("%s: UTC %s, want %s", name, got.UTC(), tc.utc)
		}
	}
}

func TestSun(t *testing.T) {
	loc := berlin(t)
	day := time.Date(2027, 6, 21, 0, 0, 0, 0, loc)
	rise, set, ok := SunTimes(day, 52.52, 13.40, loc) // Berlin
	if !ok || rise.In(loc).Hour() != 4 || set.In(loc).Hour() != 21 {
		t.Fatalf("Berlin midsummer = %v %v %v", rise.In(loc), set.In(loc), ok)
	}
	next, ok := NextSun(day, Sunset, -30*time.Minute, 52.52, 13.40, loc)
	if !ok || !next.Equal(set.Add(-30*time.Minute)) {
		t.Fatalf("next sunset = %v", next)
	}
	after, _ := NextSun(next, Sunset, -30*time.Minute, 52.52, 13.40, loc)
	if after.In(loc).Day() != 22 {
		t.Fatalf("the day after = %v", after.In(loc))
	}

	// Svalbard in June: polar day, no sunset until late August.
	if _, _, ok := SunTimes(day, 78.22, 15.65, time.UTC); ok {
		t.Fatal("polar day has a sunset")
	}
	next, ok = NextSun(day, Sunset, 0, 78.22, 15.65, time.UTC)
	if !ok || next.Month() != time.August {
		t.Fatalf("first Svalbard sunset = %v %v", next, ok)
	}
	if _, ok := NextSun(day, Sunrise, 0, 90, 0, time.UTC); ok { // the pole: half a year without a sunrise
		t.Log("the pole has a sunrise within a year, as it should in March")
	}
}

func TestRestore(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		deadline time.Time
		wait     time.Duration
		drop     bool
	}{
		{now.Add(time.Minute), time.Minute, false},
		{now, 0, false},
		{now.Add(-RestoreGrace), 0, false},
		{now.Add(-RestoreGrace - time.Second), 0, true},
	} {
		if w, d := Restore(now, tc.deadline); w != tc.wait || d != tc.drop {
			t.Errorf("Restore(%v) = %v %v", tc.deadline, w, d)
		}
	}
}

type recorder struct {
	mu  sync.Mutex
	got []time.Time
}

func (r *recorder) fn(at time.Time) {
	r.mu.Lock()
	r.got = append(r.got, at)
	r.mu.Unlock()
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.got)
}

func TestJobs(t *testing.T) {
	start := time.Date(2027, 1, 5, 6, 0, 0, 0, time.UTC)
	clk := clock.NewFake(start)
	s := New(clk)
	defer s.Close()
	utc := func() *time.Location { return time.UTC }
	var r recorder
	j := s.Every(Daily(rules.Clock{Hour: 7}, nil, utc), r.fn)
	if want := start.Add(time.Hour); !j.At().Equal(want) {
		t.Fatalf("At = %v", j.At())
	}
	clk.Advance(48 * time.Hour) // two 07:00s; now 06:00 on the 7th
	if r.count() != 2 || !r.got[1].Equal(start.Add(25*time.Hour)) {
		t.Fatalf("fired %v", r.got)
	}

	// The wall clock jumps 2 h past the next 07:00 (NTP): it fires once at
	// the next resync, not twice, and the following one is a day later.
	clk.Jump(time.Hour + 59*time.Minute) // now 07:59 on the 7th
	clk.Advance(time.Minute)
	if r.count() != 3 {
		t.Fatalf("after the jump: %v", r.got)
	}
	if next := j.At(); next.Hour() != 7 || !next.After(clk.Now()) {
		t.Fatalf("next = %v", next)
	}
	clk.Advance(2 * time.Hour)
	if r.count() != 3 {
		t.Fatal("fired again after the jump")
	}

	// The wall clock jumps back: the job doesn't fire early.
	clk.Jump(-30 * time.Minute)
	clk.Advance(time.Hour)
	if r.count() != 3 {
		t.Fatal("fired early after a jump back")
	}

	// A sun job without a location stays idle until Reset finds one.
	place := Place{Loc: time.UTC}
	var mu sync.Mutex
	sun := s.Every(Sun(Sunset, 0, func() Place { mu.Lock(); defer mu.Unlock(); return place }), r.fn)
	if !sun.At().IsZero() {
		t.Fatal("sun job armed without a location")
	}
	mu.Lock()
	place = Place{Loc: time.UTC, Lat: 52.52, Lon: 13.40, Has: true}
	mu.Unlock()
	sun.Reset()
	if sun.At().IsZero() {
		t.Fatal("sun job not armed after Reset")
	}
	sun.Stop()
	sun.Stop()
	if !sun.At().IsZero() {
		t.Fatal("stopped job armed")
	}

	j.Reset()
	s.Close()
	s.Close()
	before := r.count()
	clk.Advance(72 * time.Hour)
	if r.count() != before || clk.Pending() != 0 {
		t.Fatalf("closed scheduler fired or left timers: %d pending", clk.Pending())
	}
	if late := s.Every(Daily(rules.Clock{}, nil, utc), r.fn); !late.At().IsZero() {
		t.Fatal("a job on a closed scheduler armed")
	}
}

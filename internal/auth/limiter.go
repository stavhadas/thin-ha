package auth

import (
	"net/netip"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// Login limits (FR-65, contracts.md §2.9).
const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
	lockout       = 15 * time.Minute
)

// limiter counts failed logins per client address. It lives in memory: a
// restart forgets it, and no failed login writes to the SD card.
type limiter struct {
	clk clock.Clock
	mu  sync.Mutex
	by  map[string]*attempts
}

type attempts struct {
	failures []time.Time // within failureWindow, oldest first
	until    time.Time   // locked out until then
}

func newLimiter(clk clock.Clock) *limiter {
	return &limiter{clk: clk, by: map[string]*attempts{}}
}

// limitKey groups addresses that one client can pick freely: an IPv6 host
// owns its whole /64.
func limitKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}
	a = a.Unmap().WithZone("")
	if a.Is4() {
		return a.String()
	}
	p, _ := a.Prefix(64) // 64 is always valid for IPv6
	return p.String()
}

// wait returns how long ip is still locked out, 0 if it isn't.
func (l *limiter) wait(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.by[limitKey(ip)]
	if a == nil {
		return 0
	}
	return max(0, a.until.Sub(l.clk.Now()))
}

// fail records a failed login. The maxFailures-th one within the window
// starts a lockout.
func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	key := limitKey(ip)
	a := l.by[key]
	if a == nil {
		a = &attempts{}
		l.by[key] = a
	}
	a.prune(now)
	a.failures = append(a.failures, now)
	if len(a.failures) >= maxFailures {
		a.failures, a.until = nil, now.Add(lockout)
	}
}

func (a *attempts) prune(now time.Time) {
	for len(a.failures) > 0 && now.Sub(a.failures[0]) >= failureWindow {
		a.failures = a.failures[1:]
	}
}

// purge forgets addresses with nothing left to remember.
func (l *limiter) purge() {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	for k, a := range l.by {
		a.prune(now)
		if len(a.failures) == 0 && !a.until.After(now) {
			delete(l.by, k)
		}
	}
}

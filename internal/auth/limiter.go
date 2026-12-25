package auth

import (
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/stavhadas/thin-ha/internal/clock"
)

// Login limits (FR-65, contracts.md §2.9).
const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
	lockout       = 15 * time.Minute

	// All remote logins together (FR-67, decision 0017).
	maxRemoteFailures = 30
	remoteLockout     = 5 * time.Minute
)

// limiter counts failed logins per key, such as a client address. It lives
// in memory: a restart forgets it, and no failed login writes to the SD card.
type limiter struct {
	clk     clock.Clock
	max     int           // this many failures within failureWindow …
	lockout time.Duration // … lock the key for this long
	mu      sync.Mutex
	by      map[string]*attempts
}

type attempts struct {
	failures []time.Time // within failureWindow, oldest first
	until    time.Time   // locked out until then
}

func newLimiter(clk clock.Clock, maxFail int, lock time.Duration) *limiter {
	return &limiter{clk: clk, max: maxFail, lockout: lock, by: map[string]*attempts{}}
}

// limits are the limiters of a Manager. Remote logins have their own, so
// that an attack from the internet never locks a login on the LAN (FR-67).
type limits struct {
	lan                               *limiter // per address
	remoteIP, remoteUser, remoteTotal *limiter
}

func newLimits(clk clock.Clock) limits {
	return limits{lan: newLimiter(clk, maxFailures, lockout), remoteIP: newLimiter(clk, maxFailures, lockout),
		remoteUser: newLimiter(clk, maxFailures, lockout), remoteTotal: newLimiter(clk, maxRemoteFailures, remoteLockout)}
}

// gate is one limiter that applies to a login attempt, and its key there.
type gate struct {
	*limiter
	key string
}

// attempt is the gates of one login attempt.
type attempt []gate

// attempt returns the limits for a login as username from c. An unknown
// username is counted like a known one, so the limit doesn't tell them apart.
func (l limits) attempt(c Client, username string) attempt {
	ip := limitKey(c.IP)
	if !c.Remote {
		return attempt{{l.lan, ip}}
	}
	return attempt{{l.remoteIP, ip}, {l.remoteUser, strings.ToLower(username)}, {l.remoteTotal, ""}}
}

// wait returns how long the attempt has to wait, 0 if it may go on.
func (a attempt) wait() time.Duration {
	var d time.Duration
	for _, g := range a {
		d = max(d, g.wait(g.key))
	}
	return d
}

func (a attempt) fail() {
	for _, g := range a {
		g.fail(g.key)
	}
}

func (l limits) purge() {
	for _, x := range []*limiter{l.lan, l.remoteIP, l.remoteUser, l.remoteTotal} {
		x.purge()
	}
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

// wait returns how long key is still locked out, 0 if it isn't.
func (l *limiter) wait(key string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	a := l.by[key]
	if a == nil {
		return 0
	}
	return max(0, a.until.Sub(l.clk.Now()))
}

// fail records a failed login. The max-th one within the window starts a
// lockout.
func (l *limiter) fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.clk.Now()
	a := l.by[key]
	if a == nil {
		a = &attempts{}
		l.by[key] = a
	}
	a.prune(now)
	a.failures = append(a.failures, now)
	if len(a.failures) >= l.max {
		a.failures, a.until = nil, now.Add(l.lockout)
	}
}

func (a *attempts) prune(now time.Time) {
	for len(a.failures) > 0 && now.Sub(a.failures[0]) >= failureWindow {
		a.failures = a.failures[1:]
	}
}

// purge forgets keys with nothing left to remember.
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

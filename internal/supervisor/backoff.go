package supervisor

import "time"

// backoff is the restart delay after consecutive failures (arch §8.7).
var backoff = []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 15 * time.Second}

// Backoff decides how long to wait before a child process starts again
// (arch §8.7). The zero value is ready to use.
type Backoff struct {
	failures    []time.Time // within degradedWindow
	consecutive int
}

// Next records that the process ended at now after running for ran. It
// returns how long to wait, and whether the process keeps failing.
func (b *Backoff) Next(now time.Time, ran time.Duration) (wait time.Duration, degraded bool) {
	if ran >= stableAfter {
		b.consecutive = 0
	}
	kept := b.failures[:0]
	for _, t := range b.failures {
		if now.Sub(t) < degradedWindow {
			kept = append(kept, t)
		}
	}
	b.failures = append(kept, now)
	wait = backoff[min(b.consecutive, len(backoff)-1)]
	b.consecutive++
	if len(b.failures) >= degradedAfter {
		return degradedRetry, true
	}
	return wait, false
}

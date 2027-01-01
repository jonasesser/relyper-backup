// Package pruneretry is Relyper-owned: when to repeat a failed prune. A
// prune often runs only once a month; without a retry one dropped connection
// would leave old data on the storage until the next month.
package pruneretry

import "time"

// delays after the first, second and third failure in a row. After that the
// normal schedule applies again.
var delays = []time.Duration{6 * time.Hour, 24 * time.Hour, 72 * time.Hour}

// grace is used when the retry is already due, e.g. after a restart.
const grace = 10 * time.Minute

// MaxFailures is the number of failures in a row worth counting.
const MaxFailures = 4

// Next returns when to run a prune that failed failures times in a row, the
// last time at lastFailure. scheduled is the next regular run; it wins when
// it is earlier, when nothing failed and when all retries are used up.
func Next(scheduled, lastFailure time.Time, failures int, now time.Time) time.Time {
	if failures < 1 || failures > len(delays) {
		return scheduled
	}
	at := lastFailure.Add(delays[failures-1])
	if at.Before(now) {
		at = now.Add(grace)
	}
	if scheduled.Before(at) {
		return scheduled
	}
	return at
}

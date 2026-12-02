package infra

import (
	"testing"
	"time"

	"github.com/garethgeorge/backrest/pkg/restic"
)

func TestLockOwnersAndVerdict(t *testing.T) {
	now := time.Date(2026, 12, 2, 1, 0, 0, 0, time.UTC)
	raw := []restic.LockInfo{
		{ID: "b", Time: now.Add(-10 * time.Minute), Hostname: "old", PID: 7, Exclusive: true},
		{ID: "a", Time: now.Add(-20 * time.Minute), Hostname: "elsewhere", PID: 9},
	}
	locks := lockOwners(raw, "cur", map[string]bool{"old": true}, now)
	if len(locks) != 2 || locks[0].Host != "elsewhere" || locks[0].Owner != LockOtherComputer || locks[1].Owner != LockEarlierContainer || !locks[1].Stale {
		t.Fatalf("owners: %+v", locks)
	}
	if locks[1].AgeMinutes != 10 {
		t.Fatalf("age: %v", locks[1].AgeMinutes)
	}
	if ok, _, warn := lockVerdict(locks, false); !ok || warn == "" {
		t.Fatalf("other computer: ok=%v warn=%q", ok, warn)
	}
	if ok, _, warn := lockVerdict(locks[1:], false); !ok || warn != "" {
		t.Fatalf("earlier container only: ok=%v warn=%q", ok, warn)
	}
	if ok, reason, _ := lockVerdict(locks, true); ok || reason == "" {
		t.Fatal("must refuse while a restore test runs")
	}
	mine := lockOwners([]restic.LockInfo{{ID: "c", Time: now, Hostname: "cur", PID: 3}}, "cur", nil, now)
	if ok, _, _ := lockVerdict(append(locks, mine...), false); ok {
		t.Fatal("must refuse while a process of this container holds a lock")
	}
	if ok, _, _ := lockVerdict(nil, false); ok {
		t.Fatal("nothing to remove")
	}
	// The token does not depend on the order and changes with the set.
	if lockToken(raw) != lockToken([]restic.LockInfo{raw[1], raw[0]}) || lockToken(raw) == lockToken(raw[:1]) {
		t.Fatal("token")
	}
}

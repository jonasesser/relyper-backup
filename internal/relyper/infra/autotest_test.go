package infra

import (
	"testing"
	"time"
)

func TestNextTest(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	week := 7 * 24 * time.Hour
	last := fmtTime(now.Add(-2 * time.Hour))
	old := fmtTime(now.Add(-30 * time.Hour))

	// A passed database test of the newest snapshot waits for a backup.
	n := nextTest(last, true, false, true, week, now)
	if !n.AfterBackup || n.due(now) || n.At != fmtTime(now.Add(-2*time.Hour).Add(week)) {
		t.Fatalf("passed, nothing new: %+v", n)
	}
	// A newer snapshot is tested once the gap is over.
	n = nextTest(last, true, true, true, week, now)
	if n.AfterBackup || n.due(now) || n.At != fmtTime(now.Add(-2*time.Hour).Add(retestGap)) {
		t.Fatalf("newer snapshot, recent test: %+v", n)
	}
	if n = nextTest(old, true, true, true, week, now); !n.due(now) {
		t.Fatalf("newer snapshot, old test: %+v", n)
	}
	// A failed test is repeated after the gap, also without a new snapshot.
	if n = nextTest(old, false, false, true, week, now); !n.due(now) {
		t.Fatalf("failed: %+v", n)
	}
	if n = nextTest(old, false, false, false, week, now); !n.due(now) {
		t.Fatalf("failed file test: %+v", n)
	}
	// File tests ignore new snapshots and run every interval.
	n = nextTest(old, true, true, false, week, now)
	if n.AfterBackup || n.due(now) {
		t.Fatalf("file test: %+v", n)
	}
	if n = nextTest(fmtTime(now.Add(-8*24*time.Hour)), true, false, false, week, now); !n.due(now) {
		t.Fatalf("file test after interval: %+v", n)
	}
	// A short interval wins over the gap.
	if n = nextTest(fmtTime(now.Add(-2*time.Hour)), false, false, true, time.Hour, now); !n.due(now) {
		t.Fatalf("short interval: %+v", n)
	}
	// Unreadable time: due.
	if n = nextTest("", true, false, true, week, now); !n.due(now) {
		t.Fatalf("no time: %+v", n)
	}
}

func TestUsedSnapshot(t *testing.T) {
	r := VerifyRecord{SnapshotID: "a", Snapshots: []VerifySnapshot{{SnapshotID: "a"}, {SnapshotID: "b"}}}
	if !usedSnapshot(r, "a") || !usedSnapshot(r, "b") || usedSnapshot(r, "c") {
		t.Fatal("usedSnapshot")
	}
}

package pruneretry

import (
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	month := now.AddDate(0, 1, 0)
	for _, c := range []struct {
		name      string
		scheduled time.Time
		last      time.Time
		failures  int
		want      time.Time
	}{
		{"no failure", month, time.Time{}, 0, month},
		{"first", month, now, 1, now.Add(6 * time.Hour)},
		{"second", month, now, 2, now.Add(24 * time.Hour)},
		{"third", month, now, 3, now.Add(72 * time.Hour)},
		{"gives up", month, now, 4, month},
		{"schedule is earlier", now.Add(time.Hour), now, 1, now.Add(time.Hour)},
		{"overdue after a restart", month, now.Add(-20 * time.Hour), 1, now.Add(grace)},
	} {
		if got := Next(c.scheduled, c.last, c.failures, now); !got.Equal(c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

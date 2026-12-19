// relyper: Relyper Backup addition, not part of upstream Backrest.

package mcp

import (
	"testing"
	"time"
)

func TestPlanOverdue(t *testing.T) {
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		next time.Time
		want bool
	}{
		{now.Add(time.Hour), false},
		{now.Add(-30 * time.Minute), false},
		{now.Add(-2 * time.Hour), true},
		{now.Add(-12 * 24 * time.Hour), true},
	}
	for _, c := range cases {
		if got := planOverdue(c.next.UnixMilli(), now); got != c.want {
			t.Errorf("next %s: got %v", c.next, got)
		}
	}
	if planOverdue(0, now) {
		t.Error("no next run must not be overdue")
	}
}

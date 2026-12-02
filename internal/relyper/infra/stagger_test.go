package infra

import (
	"testing"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

func cronPlan(id, repo, cron string) *v1.Plan {
	return &v1.Plan{Id: id, Repo: repo, Schedule: &v1.Schedule{Schedule: &v1.Schedule_Cron{Cron: cron}}}
}

func TestStaggerCron(t *testing.T) {
	var plans []*v1.Plan
	var got []string
	for i := 0; i < 3; i++ {
		c := staggerCron(plans, defaultFilesCron)
		got = append(got, c)
		plans = append(plans, cronPlan("p", "r", c))
	}
	if got[0] != "0 1 * * *" || got[1] != "20 1 * * *" || got[2] != "40 1 * * *" {
		t.Fatalf("daily: %v", got)
	}
	// An existing plan at 01:05 takes the 01:00 slot.
	if c := staggerCron([]*v1.Plan{cronPlan("x", "r", "5 1 * * *")}, defaultFilesCron); c != "20 1 * * *" {
		t.Fatalf("near slot: %s", c)
	}
	// Database plans: 5 minutes apart.
	plans = []*v1.Plan{cronPlan("a", "r", "10 */6 * * *"), cronPlan("b", "r", "15 */6 * * *")}
	if c := staggerCron(plans, defaultDatabaseCron); c != "20 */6 * * *" {
		t.Fatalf("six-hourly: %s", c)
	}
	// Other schedules stay.
	if c := staggerCron(plans, "0 4 * * 0"); c != "0 4 * * 0" {
		t.Fatalf("custom: %s", c)
	}
	// All slots taken: the least used one.
	plans = nil
	for i := 0; i < 16; i++ {
		plans = append(plans, cronPlan("p", "r", staggerCron(plans, defaultFilesCron)))
	}
	if c := plans[15].Schedule.GetCron(); c != "0 1 * * *" {
		t.Fatalf("wrap: %s", c)
	}
}

func TestSameStartTimes(t *testing.T) {
	cfg := &v1.Config{Plans: []*v1.Plan{
		cronPlan("a", "r", "30 2 * * *"), cronPlan("b", "r", "30 2 * * *"),
		cronPlan("c", "other", "30 2 * * *"), cronPlan("d", "r", "0 1 * * *"),
		{Id: "e", Repo: "r", Schedule: &v1.Schedule{Schedule: &v1.Schedule_Disabled{Disabled: true}}},
	}}
	g := SameStartTimes(cfg)
	if len(g) != 1 || g[0].Repo != "r" || len(g[0].Plans) != 2 {
		t.Fatalf("%+v", g)
	}
}

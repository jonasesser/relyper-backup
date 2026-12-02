// Relyper-owned: spread the start times of backup plans (relyper #100), so
// that not every plan of a host starts at the same minute.
package infra

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	v1 "github.com/garethgeorge/backrest/gen/go/v1"
)

// The default schedules of new plans; a plan created with one of them gets
// the next free start time instead.
const (
	defaultFilesCron    = "30 2 * * *"
	defaultDatabaseCron = "15 */6 * * *"
)

// Daily file backups start between 01:00 and 05:40, 20 minutes apart.
// Database plans run every 6 hours, 5 minutes apart from minute 10 on.
const (
	dailyFirst = 60
	dailyLast  = 5*60 + 40
	dailyStep  = 20
	sixFirst   = 10
	sixLast    = 55
	sixStep    = 5
)

// cronParts splits a 5-field cron expression of the forms "M H * * *" and
// "M */6 * * *".
func cronParts(cron string) (minute int, hour string, ok bool) {
	f := strings.Fields(cron)
	if len(f) != 5 || f[2] != "*" || f[3] != "*" || f[4] != "*" {
		return 0, "", false
	}
	m, err := strconv.Atoi(f[0])
	if err != nil || m < 0 || m > 59 {
		return 0, "", false
	}
	return m, f[1], true
}

// dailyMinute is the minute of the day of a daily cron, or -1.
func dailyMinute(cron string) int {
	m, h, ok := cronParts(cron)
	if !ok {
		return -1
	}
	hh, err := strconv.Atoi(h)
	if err != nil || hh < 0 || hh > 23 {
		return -1
	}
	return hh*60 + m
}

func planCron(p *v1.Plan) string {
	if p.GetSchedule().GetDisabled() {
		return ""
	}
	return p.GetSchedule().GetCron()
}

// staggerCron returns the next free start time for a plan with a default
// schedule; any other schedule stays as it is.
func staggerCron(plans []*v1.Plan, cron string) string {
	switch cron {
	case defaultFilesCron:
		used := map[int]int{}
		for _, p := range plans {
			if m := dailyMinute(planCron(p)); m >= 0 {
				used[m]++
			}
		}
		busy := func(slot int) int {
			n := 0
			for m, c := range used {
				if m > slot-dailyStep/2 && m < slot+dailyStep/2 {
					n += c
				}
			}
			return n
		}
		best, bestN := -1, 0
		for slot := dailyFirst; slot <= dailyLast; slot += dailyStep {
			if n := busy(slot); best < 0 || n < bestN {
				best, bestN = slot, n
			}
		}
		return fmt.Sprintf("%d %d * * *", best%60, best/60)
	case defaultDatabaseCron:
		used := map[int]int{}
		for _, p := range plans {
			if m, h, ok := cronParts(planCron(p)); ok && h == "*/6" {
				used[m]++
			}
		}
		best, bestN := -1, 0
		for m := sixFirst; m <= sixLast; m += sixStep {
			if n := used[m]; best < 0 || n < bestN {
				best, bestN = m, n
			}
		}
		return fmt.Sprintf("%d */6 * * *", best)
	}
	return cron
}

// staggerPlan gives a new plan with a default schedule the next free start
// time among plans.
func staggerPlan(plans []*v1.Plan, plan *v1.Plan) {
	c, ok := plan.GetSchedule().GetSchedule().(*v1.Schedule_Cron)
	if !ok {
		return
	}
	if n := staggerCron(plans, c.Cron); n != c.Cron {
		plan.Schedule = &v1.Schedule{Schedule: &v1.Schedule_Cron{Cron: n}, Clock: plan.Schedule.GetClock()}
	}
}

// SameStart lists groups of enabled plans of one repository that start at
// the same time, e.g. "ftp: a, b, c at 30 2 * * *".
type SameStart struct {
	Repo  string   `json:"repo"`
	Cron  string   `json:"cron"`
	Plans []string `json:"plans"`
}

// SameStartTimes finds plans of one repository with the same cron schedule.
func SameStartTimes(cfg *v1.Config) []SameStart {
	groups := map[string]*SameStart{}
	var keys []string
	for _, p := range cfg.GetPlans() {
		cron := planCron(p)
		if cron == "" {
			continue
		}
		k := p.GetRepo() + "\x00" + cron
		g := groups[k]
		if g == nil {
			g = &SameStart{Repo: p.GetRepo(), Cron: cron}
			groups[k] = g
			keys = append(keys, k)
		}
		g.Plans = append(g.Plans, p.GetId())
	}
	sort.Strings(keys)
	var out []SameStart
	for _, k := range keys {
		if g := groups[k]; len(g.Plans) > 1 {
			out = append(out, *g)
		}
	}
	return out
}

package program

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

var (
	dailyPattern  = regexp.MustCompile(`^daily ([01]\d|2[0-3]):([0-5]\d)$`)
	weeklyPattern = regexp.MustCompile(`^weekly\((MON|TUE|WED|THU|FRI|SAT|SUN)\) ([01]\d|2[0-3]):([0-5]\d)$`)
	weekdays      = map[string]time.Weekday{
		"SUN": time.Sunday, "MON": time.Monday, "TUE": time.Tuesday, "WED": time.Wednesday,
		"THU": time.Thursday, "FRI": time.Friday, "SAT": time.Saturday,
	}
)

const ScheduleRule = "manual, daily HH:MM or weekly(MON) HH:MM, in UTC"

func ScheduleExpression(schedule string) (string, bool) {
	if m := dailyPattern.FindStringSubmatch(schedule); m != nil {
		return fmt.Sprintf("cron(%s %s * * ? *)", m[2], m[1]), true
	}
	if m := weeklyPattern.FindStringSubmatch(schedule); m != nil {
		return fmt.Sprintf("cron(%s %s ? * %s *)", m[3], m[2], m[1]), true
	}
	return "", false
}

func NextRun(schedule string, now time.Time) (time.Time, bool) {
	now = now.UTC()
	var clock, day string
	if m := dailyPattern.FindStringSubmatch(schedule); m != nil {
		clock = m[1] + ":" + m[2]
	} else if m := weeklyPattern.FindStringSubmatch(schedule); m != nil {
		day, clock = m[1], m[2]+":"+m[3]
	} else {
		return time.Time{}, false
	}
	at, err := time.Parse("15:04", clock)
	if err != nil {
		return time.Time{}, false
	}
	hour, minute := at.Hour(), at.Minute()
	next := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, time.UTC)
	for !next.After(now) || (day != "" && next.Weekday() != weekdays[day]) {
		next = next.AddDate(0, 0, 1)
	}
	return next, true
}

func IsScheduled(s Spec) bool {
	return s.Schedule != "" && s.Schedule != ScheduleManual
}

func ReceiptDays(s Spec) int {
	if s.Receipts == nil || s.Receipts.WindowDays == 0 {
		return DefaultReceiptDays
	}
	return s.Receipts.WindowDays
}

func checkSchedule(r *report, s Spec) {
	if IsScheduled(s) {
		if _, ok := ScheduleExpression(s.Schedule); !ok {
			r.addProblem("schedule", "must be %s", ScheduleRule)
		}
	}
	if s.Approve != "" && !slices.Contains(ApproveModes, s.Approve) {
		r.addProblem("approve", "must be one of %s", strings.Join(ApproveModes, ", "))
	}
	checkOutcome(r, s)
	if s.Receipts != nil && (s.Receipts.WindowDays < 1 || s.Receipts.WindowDays > MaxReceiptDays) {
		r.addProblem("receipts.window_days", "must be from 1 to %d", MaxReceiptDays)
	}
}

func checkOutcome(r *report, s Spec) {
	switch {
	case s.Success == MetricOutcomeQuery && (s.Outcome == nil || strings.TrimSpace(s.Outcome.SQL) == ""):
		r.addProblem("outcome.sql", "is required when success is %s", MetricOutcomeQuery)
	case s.Outcome != nil && (s.Outcome.WindowDays < 0 || s.Outcome.WindowDays > MaxOutcomeDays):
		r.addProblem("outcome.window_days", "must be from 0 to %d", MaxOutcomeDays)
	}
}

func checkHandOff(r *report, path string, a Action) {
	if !slices.Contains(HandOffTargets, a.To) {
		r.addProblem(path+".to", "must be one of %s", strings.Join(HandOffTargets, ", "))
	}
	if a.Format != "" && !slices.Contains(HandOffFormats, a.Format) {
		r.addProblem(path+".format", "must be one of %s", strings.Join(HandOffFormats, ", "))
	}
	if a.Suggested == "" {
		r.addProblem(path+".suggested", "is required, a label such as loyalty_offer")
	}
}

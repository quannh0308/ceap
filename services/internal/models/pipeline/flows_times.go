package pipeline

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

var (
	cronDaily  = regexp.MustCompile(`^cron\((\d+) (\d+) \* \* \? \*\)$`)
	cronWeekly = regexp.MustCompile(`^cron\((\d+) (\d+) \? \* ([A-Z]{3}) \*\)$`)
	dayNames   = map[string]time.Weekday{"SUN": time.Sunday, "MON": time.Monday, "TUE": time.Tuesday, "WED": time.Wednesday, "THU": time.Thursday, "FRI": time.Friday, "SAT": time.Saturday}
)

// Median is the middle value of a list of seconds; the mean of the two middle values when the count is even.
func Median(xs []int64) int64 {
	if len(xs) == 0 {
		return 0
	}
	s := slices.Clone(xs)
	slices.Sort(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// TypicalOf is the median of the newest 10 succeeded runs, newest first; none under 3 runs.
func TypicalOf(succeeded []int64, source string) *Typical {
	if len(succeeded) > typicalRuns {
		succeeded = succeeded[:typicalRuns]
	}
	if len(succeeded) < minTypicalRuns {
		return nil
	}
	return &Typical{Seconds: Median(succeeded), Runs: len(succeeded), Source: source}
}

// NextCron reads the two cron forms CEAP writes, daily and weekly in UTC, and gives the next time after now.
func NextCron(expr string, now time.Time) (time.Time, bool) {
	var minute, hour, day string
	if m := cronDaily.FindStringSubmatch(expr); m != nil {
		minute, hour = m[1], m[2]
	} else if m := cronWeekly.FindStringSubmatch(expr); m != nil {
		minute, hour, day = m[1], m[2], m[3]
	} else {
		return time.Time{}, false
	}
	h, _ := strconv.Atoi(hour)
	mm, _ := strconv.Atoi(minute)
	now = now.UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), h, mm, 0, 0, time.UTC)
	for !next.After(now) || (day != "" && next.Weekday() != dayNames[day]) {
		next = next.AddDate(0, 0, 1)
	}
	return next, true
}

// CronWords says a cron expression in words, such as "Every Monday 03:00 UTC".
func CronWords(expr string) string {
	if m := cronDaily.FindStringSubmatch(expr); m != nil {
		return fmt.Sprintf("Every day %s UTC", clock(m[2], m[1]))
	}
	if m := cronWeekly.FindStringSubmatch(expr); m != nil {
		return fmt.Sprintf("Every %s %s UTC", dayNames[m[3]].String(), clock(m[2], m[1]))
	}
	return ""
}

// ScheduleWords says a program schedule, "daily HH:MM" or "weekly(MON) HH:MM", in words.
func ScheduleWords(schedule string) string {
	if day, clk, ok := strings.Cut(strings.TrimPrefix(schedule, "weekly("), ") "); ok && strings.HasPrefix(schedule, "weekly(") {
		return fmt.Sprintf("Every %s %s UTC", dayNames[day].String(), clk)
	}
	if clk, ok := strings.CutPrefix(schedule, "daily "); ok {
		return "Every day " + clk + " UTC"
	}
	return "When you start it"
}

func clock(hour, minute string) string {
	h, _ := strconv.Atoi(hour)
	m, _ := strconv.Atoi(minute)
	return fmt.Sprintf("%02d:%02d", h, m)
}

// JobCost is the cost of a Glue run from its DPU-seconds, at the stage's DPU-hour price.
func JobCost(dpuSeconds float64) float64 {
	return dpuSeconds / 3600 * org.USDPerDPUHour
}

// summariseJobRuns fills a flow's last run, typical time and cost from the family's Glue runs, newest first.
func (r *flowReader) summariseJobRuns(f *Flow, runs []JobRun, perMonth float64) {
	if len(runs) == 0 {
		return
	}
	last := runs[0]
	f.Last = &LastRun{ID: last.ID, At: last.Start, Result: jobResult(last.State), Source: SourceJobRun, Execution: r.engineerExecution(last.ID)}
	var ok []int64
	var month float64
	for i := range runs {
		run := &runs[i]
		if run.State == "SUCCEEDED" && !run.Stop.IsZero() {
			ok = append(ok, int64(run.Stop.Sub(run.Start).Seconds()))
		}
		if r.in.Now.Sub(run.Start) <= monthWindow {
			month += JobCost(run.DPUSeconds)
		}
	}
	f.Typical = TypicalOf(ok, SourceJobRun)
	r.finishLast(f, last.Start, last.Stop, last.State == "RUNNING" || last.State == "STARTING" || last.State == "WAITING")
	f.Cost = Cost{PerRunUSD: JobCost(last.DPUSeconds), PerMonthUSD: month, Source: SourceJobRun, Known: true}
	if len(runs) < 2 {
		f.Cost.PerMonthUSD, f.Cost.Estimate = perMonth*f.Cost.PerRunUSD, true
	}
}

// finishLast sets the last run's duration, or how long it has run and whether that is slower than usual.
func (r *flowReader) finishLast(f *Flow, start, stop time.Time, running bool) {
	if running {
		f.Running = true
		f.Last.Result = StepRunningState
		f.Last.RunningSeconds = int64(r.in.Now.Sub(start).Seconds())
		f.Slower = f.Typical != nil && f.Last.RunningSeconds > 2*f.Typical.Seconds
		return
	}
	if !stop.IsZero() {
		f.Last.Seconds = int64(stop.Sub(start).Seconds())
	}
}

func jobResult(state string) string {
	switch state {
	case "SUCCEEDED":
		return "succeeded"
	case "FAILED", "TIMEOUT", "ERROR", "STOPPED":
		return "failed"
	}
	return StepRunningState
}

// summariseExecutions fills a flow's last run and typical time from its executions, newest first.
func (r *flowReader) summariseExecutions(f *Flow, runs []Execution) {
	if len(runs) == 0 {
		return
	}
	last := runs[0]
	f.Last = &LastRun{ID: last.Name, At: last.Start, Result: executionResult(last.Status), Source: SourceExecution, Execution: r.engineerExecution(last.ARN)}
	var ok []int64
	for _, e := range runs {
		if e.Status == "SUCCEEDED" && !e.Stop.IsZero() {
			ok = append(ok, int64(e.Stop.Sub(e.Start).Seconds()))
		}
	}
	f.Typical = TypicalOf(ok, SourceExecution)
	r.finishLast(f, last.Start, last.Stop, last.Status == "RUNNING")
}

func executionResult(status string) string {
	switch status {
	case "SUCCEEDED":
		return "succeeded"
	case "RUNNING":
		return StepRunningState
	}
	return "failed"
}

// runsPerMonth is how often a cron expression fires in 30 days.
func runsPerMonth(expr string) float64 {
	switch {
	case cronDaily.MatchString(expr):
		return 30
	case cronWeekly.MatchString(expr):
		return 30.0 / 7
	}
	return 1
}

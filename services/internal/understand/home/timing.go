package home

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	StepDone        = "done"
	StepRunning     = "running"
	StepFailed      = "failed"
	StepSkipped     = "skipped"
	StepNotStarted  = "not_started"
	StepNotRecorded = "not_recorded"

	SourceGlue   = "glue_job_run"
	SourceStates = "state_times"
	SourceMining = "mining_record"

	StepMining = "mining"

	// MinWaitSeconds is the gap between the reservation and the Glue start that counts as waiting for a free slot.
	MinWaitSeconds = 60
)

// LoadSteps are the steps of one load in the order they run.
var LoadSteps = []string{"copy", "ingest", "profile", "checks", "anomaly", StepMining}

// StepTime is how long one step of one version took, from a named record.
type StepTime struct {
	Step, State, Source, Reason string
	Seconds, ExpectedSeconds    int64
	TimeoutSeconds              int64
	WaitedSeconds               int64
	Rows                        int64
	CostUSD, EstimateUSD        float64
	Runs                        int
}

// LoadTime is one version's load, end to end and per step.
type LoadTime struct {
	Dataset                  string
	Version                  int
	Rows                     int64
	WallSeconds, WaitSeconds int64
	CostUSD                  float64
	Recorded, Running        bool
	Steps                    []StepTime
}

// TableTimes are the first and the latest load times of one table of the family.
type TableTimes struct {
	Dataset                     string
	FirstVersion, LatestVersion int
	FirstSeconds, LatestSeconds int64
}

// Timing is how long the family's main table took to load, first and latest, and every table's load times.
type Timing struct {
	First, Latest *LoadTime
	Tables        []TableTimes
}

// BuildTiming reads the load times kept on the version items of the family's tables and on its mining record.
func BuildTiming(f Family, versions map[string][]dataset.Dataset, mined business.Stored, now time.Time) Timing {
	var t Timing
	for i := range f.Members {
		id := f.Members[i].Dataset
		first, latest, ok := firstAndLatest(versions[id])
		if !ok {
			continue
		}
		a, b := TimeLoad(first, mined, now), TimeLoad(latest, mined, now)
		t.Tables = append(t.Tables, TableTimes{Dataset: id, FirstVersion: first.Version, LatestVersion: latest.Version,
			FirstSeconds: a.WallSeconds, LatestSeconds: b.WallSeconds})
		if id == f.ID {
			t.First = &a
			if latest.Version != first.Version {
				t.Latest = &b
			}
		}
	}
	return t
}

func firstAndLatest(all []dataset.Dataset) (first, latest dataset.Dataset, ok bool) {
	if len(all) == 0 {
		return first, latest, false
	}
	byVersion := slices.Clone(all)
	slices.SortFunc(byVersion, func(a, b dataset.Dataset) int { return cmp.Compare(a.Version, b.Version) })
	return byVersion[0], byVersion[len(byVersion)-1], true
}

// TimeLoad is one version's load: wall time from the flow start to the end of its last step, and each step.
func TimeLoad(d dataset.Dataset, mined business.Stored, now time.Time) LoadTime {
	out := LoadTime{Dataset: d.ID, Version: d.Version, Rows: d.RowCount}
	start, end := d.FlowStartedAt, time.Time{}
	var stepSum int64
	for _, step := range LoadSteps {
		s, at, ok := timeStep(d, step, mined, now)
		if !ok {
			continue
		}
		out.Steps = append(out.Steps, s)
		out.CostUSD += s.CostUSD
		stepSum += s.Seconds
		out.Running = out.Running || s.State == StepRunning
		if !at.start.IsZero() && (start.IsZero() || at.start.Before(start)) {
			start = at.start
		}
		if at.end.After(end) {
			end = at.end
		}
	}
	out.Recorded = !d.FlowStartedAt.IsZero() || slices.ContainsFunc(d.Costs, func(c dataset.StepCost) bool { return !c.ReservedAt.IsZero() })
	if out.Running {
		end = now
	}
	if out.Recorded && end.After(start) {
		out.WallSeconds = int64(end.Sub(start).Seconds())
		out.WaitSeconds = max(0, out.WallSeconds-stepSum)
	}
	return out
}

type span struct{ start, end time.Time }

func timeStep(d dataset.Dataset, step string, mined business.Stored, now time.Time) (StepTime, span, bool) {
	if step == StepMining {
		return timeMining(d, mined)
	}
	s := StepTime{Step: step, Rows: stepRows(d, step)}
	s.ExpectedSeconds, s.TimeoutSeconds = expectedOf(d.Expected, step)
	if reason, skipped := skipReason(d, step); skipped {
		s.State, s.Reason = StepSkipped, reason
		return s, span{}, true
	}
	i := slices.IndexFunc(d.Costs, func(c dataset.StepCost) bool { return c.Step == step })
	if i < 0 {
		return s, span{}, false
	}
	c := d.Costs[i]
	s.EstimateUSD, s.CostUSD, s.Runs = c.Estimate, c.Actual, c.Runs
	begin := cmp.Or(c.StartedAt, c.ReservedAt)
	s.Source = SourceStates
	if c.RunSeconds > 0 {
		s.Source = SourceGlue
	}
	if !c.StartedAt.IsZero() && !c.ReservedAt.IsZero() {
		if w := int64(c.StartedAt.Sub(c.ReservedAt).Seconds()); w > MinWaitSeconds {
			s.WaitedSeconds = w
		}
	}
	markStep(&s, d, c, begin, now)
	return s, span{start: cmp.Or(c.ReservedAt, c.StartedAt), end: c.EndedAt}, true
}

// markStep sets a step's state and seconds from its cost record; a step of a ready version with no end is not recorded, never running.
func markStep(s *StepTime, d dataset.Dataset, c dataset.StepCost, begin, now time.Time) {
	switch {
	case !c.EndedAt.IsZero() || c.HasActual:
		s.State = StepDone
		s.Seconds = int64(c.RunSeconds)
		if s.Seconds == 0 && !c.EndedAt.IsZero() && !begin.IsZero() {
			s.Seconds = int64(c.EndedAt.Sub(begin).Seconds())
		}
	case d.Status == dataset.StatusFailed:
		s.State, s.Reason = StepFailed, d.Reason
	case d.Status == dataset.StatusReady:
		s.State = StepNotRecorded
	case !begin.IsZero():
		s.State, s.Seconds = StepRunning, int64(now.Sub(begin).Seconds())
	default:
		s.State = StepNotStarted
	}
}

func timeMining(d dataset.Dataset, mined business.Stored) (StepTime, span, bool) {
	s := StepTime{Step: StepMining, State: StepNotRecorded}
	read := slices.ContainsFunc(mined.Result.Reads, func(r business.Read) bool { return r.Dataset == d.ID && r.Version == d.Version })
	if !read || mined.Result.StartedAt.IsZero() || mined.MinedAt.Before(mined.Result.StartedAt) {
		return s, span{}, len(d.Costs) > 0
	}
	s.State, s.Source = StepDone, SourceMining
	s.Seconds = int64(mined.MinedAt.Sub(mined.Result.StartedAt).Seconds())
	return s, span{start: mined.Result.StartedAt, end: mined.MinedAt}, true
}

func stepRows(d dataset.Dataset, step string) int64 {
	if step == "copy" || step == "anomaly" {
		return 0
	}
	if d.RowCount == 0 && d.Expected != nil {
		return d.Expected.Rows
	}
	return d.RowCount
}

func expectedOf(e *dataset.Expected, step string) (expected, timeout int64) {
	if e == nil {
		return 0, 0
	}
	switch step {
	case "ingest":
		return int64(e.IngestMinutes * 60), int64(e.IngestTimeoutMinutes) * 60
	case "profile":
		return int64(e.ProfileMinutes * 60), int64(e.ProfileTimeoutMin) * 60
	}
	return 0, 0
}

func skipReason(d dataset.Dataset, step string) (string, bool) {
	for _, s := range d.Skipped {
		if strings.HasPrefix(s.Step, step) {
			return s.Reason, true
		}
	}
	return "", false
}

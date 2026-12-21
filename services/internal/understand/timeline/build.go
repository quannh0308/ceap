package timeline

import (
	"fmt"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

// Row states.
const (
	StateDone       = "done"
	StateRunning    = "running"
	StateWaiting    = "waiting"
	StateNotStarted = "not_started"
	StateFailed     = "failed"
)

// Timeline states.
const (
	Understood = "understood"
	Working    = "working"
	WaitingFor = "waiting"
	Failed     = "failed"
)

// Row is one step of a version's path: when its first run started and ended, what started it and its state. A step
// that ran again keeps its first run's times; Outcome says how often it ran again and when the last run ended.
type Row struct {
	Step, Name, Trigger, State, Outcome string
	StartedAt, EndedAt                  time.Time
	Seconds                             int
}

// briefRuns is what the brief's marks say beyond its first run: the kept understood time, the end and length of its
// latest run, and whether its marks predate the run count.
type briefRuns struct {
	closed, lastEnd time.Time
	lastSpan        time.Duration
	reran, legacy   bool
}

// Timeline is a version's path from the upload to the written brief. Seconds runs from the upload to the brief, or to
// now while CEAP still works or waits.
type Timeline struct {
	Dataset                  string
	Version                  int
	State, Waiting, Failure  string
	UploadedAt, UnderstoodAt time.Time
	Seconds                  int
	Rows                     []Row
	brief                    briefRuns
}

type stepDef struct {
	step, name string
	costs      []string
	parent     string
}

// steps are the rows in run order. A row with costs reads the times its Glue runs kept on the version; parent names
// the row whose trigger it shares.
var steps = []stepDef{
	{step: StepUpload, name: "Upload received"},
	{step: StepIngest, name: "Load the rows", costs: []string{"ingest"}, parent: StepUpload},
	{step: StepProfile, name: "Profile each column", costs: []string{"profile"}, parent: StepUpload},
	{step: StepReading, name: "Read what each column means", parent: StepUpload},
	{step: StepAccept, name: "Accept the reading"},
	{step: StepChecks, name: "Check the data", costs: []string{"checks"}, parent: StepUpload},
	{step: StepAnomaly, name: "Look for odd values", costs: []string{"anomaly"}, parent: StepUpload},
	{step: StepCube, name: "Build the summary table", costs: []string{"cube"}, parent: StepUpload},
	{step: StepStory, name: "Tell the data story", parent: StepCube},
	{step: StepQuestions, name: "Ask the first questions"},
	{step: StepModels, name: "Run the models"},
	{step: StepProfiles, name: "Build the profiles", costs: []string{"profiles", "family-profiles"}, parent: StepModels},
	{step: StepForecast, name: "Forecast", costs: []string{"find-forecast"}, parent: StepModels},
	{step: StepSegments, name: "Find groups", costs: []string{"find-segments"}, parent: StepModels},
	{step: StepAnomalies, name: "Find unusual days", costs: []string{"find-anomalies"}, parent: StepModels},
	{step: StepChanges, name: "Find what changed", costs: []string{"find-changes"}, parent: StepModels},
	{step: StepAnalyst, name: "Think of ideas to test", parent: StepModels},
	{step: StepIdeas, name: "Test the ideas", costs: []string{"hypotheses"}, parent: StepModels},
	{step: StepActions, name: "Propose actions", parent: StepModels},
	{step: StepModel, name: "Learn a first model"},
	{step: StepBrief, name: "Write the brief"},
	{step: StepCorrect, name: "A person corrected the reading"},
}

// Build puts a version's marks and its Glue run times in run order. A step with neither is left out, except the
// accept step of a reading that waits for a person.
func Build(d dataset.Dataset, marks []Mark, now time.Time) Timeline {
	byStep := map[string]Mark{}
	for i := range marks {
		byStep[marks[i].Step] = marks[i]
	}
	start := runStart(d)
	upload := Mark{Step: StepUpload, Trigger: TriggerUpload, StartedAt: start, LastStarted: start, EndedAt: d.FlowStartedAt}
	if !d.FlowStartedAt.IsZero() && d.FlowStartedAt.Before(start) {
		upload.EndedAt = start
	}
	byStep[StepUpload] = upload
	triggers := map[string]string{}
	t := Timeline{Dataset: d.ID, Version: d.Version, UploadedAt: start}
	for _, def := range steps {
		first, again := firstRun(byStep[def.step])
		m, ok := mergeCosts(first, d.Costs, def.costs)
		if !ok {
			continue
		}
		m.Trigger = cmpOr(m.Trigger, triggers[def.parent], TriggerEvent)
		triggers[def.step] = m.Trigger
		r := toRow(def, m, now)
		if again != "" {
			r.Outcome = cmpJoin(r.Outcome, again)
		}
		t.Rows = append(t.Rows, r)
		if def.step == StepBrief {
			t.brief = readBriefRuns(byStep[StepBrief])
		}
	}
	t.addWaiting(d)
	t.finish(now)
	t.addFailure(d)
	return t
}

// addFailure marks a failed version: the last step that ran is the one that stopped, and the time runs to its end.
func (t *Timeline) addFailure(d dataset.Dataset) {
	if d.Status != dataset.StatusFailed {
		return
	}
	t.State, t.Waiting, t.Failure, t.UnderstoodAt = Failed, "", cmpOr(d.Reason, "the step stopped without a reason"), time.Time{}
	t.Rows = slices.DeleteFunc(t.Rows, func(r Row) bool { return r.State == StateWaiting })
	r := &t.Rows[failedRow(t.Rows)]
	r.State = StateFailed
	end := r.EndedAt
	if end.IsZero() {
		end = d.UpdatedAt
	}
	if !end.IsZero() && !r.StartedAt.IsZero() {
		r.EndedAt, r.Seconds = end, int(max(0, end.Sub(r.StartedAt).Seconds()))
	}
	if !t.UploadedAt.IsZero() && !end.IsZero() {
		t.Seconds = int(max(0, end.Sub(t.UploadedAt).Seconds()))
	}
}

// runStart is when the clock starts: the upload, or for an append dataset loaded again, the first step of the run
// that loaded it, since an earlier run that failed is not part of understanding these rows.
func runStart(d dataset.Dataset) time.Time {
	if d.Kind != dataset.KindAppend || d.Runs < 2 {
		return d.CreatedAt
	}
	var first time.Time
	for i := range d.Costs {
		c := &d.Costs[i]
		s := c.StartedAt
		if s.IsZero() || !c.ReservedAt.IsZero() && c.ReservedAt.Before(s) {
			s = c.ReservedAt
		}
		if !s.IsZero() && (first.IsZero() || s.Before(first)) {
			first = s
		}
	}
	if first.After(d.CreatedAt) {
		return first
	}
	return d.CreatedAt
}

// legacy is a mark written before runs were counted: its first run is read from its times.
func legacy(m Mark) bool {
	return m.FirstBegun.IsZero() || !m.FirstBegun.Equal(m.StartedAt)
}

// firstRun keeps a mark's first run and says in words how often it ran again. A legacy mark's first run is as long
// as its latest one.
func firstRun(m Mark) (first Mark, again string) {
	n := m.Runs - 1
	if legacy(m) {
		n = 0
		if m.LastStarted.After(m.StartedAt) {
			n = -1
		}
	}
	if n == 0 || m.StartedAt.IsZero() {
		return m, ""
	}
	running := m.EndedAt.IsZero() || m.LastStarted.After(m.EndedAt)
	lastEnd, end := m.EndedAt, m.FirstEnded
	if legacy(m) {
		end = time.Time{}
		if !running {
			end = m.StartedAt.Add(m.EndedAt.Sub(m.LastStarted))
		}
	}
	first = m
	first.LastStarted, first.EndedAt = m.StartedAt, end
	again = "Ran again since"
	if n > 0 {
		again = fmt.Sprintf("Ran again %d %s since", n, map[bool]string{true: "time", false: "times"}[n == 1])
	}
	switch {
	case running:
		again += "; running again now"
	case !lastEnd.IsZero():
		again += "; the last run ended " + lastEnd.UTC().Format("2 Jan 15:04") + " UTC"
	}
	return first, again + "."
}

func readBriefRuns(m Mark) briefRuns {
	b := briefRuns{closed: m.UnderstoodAt, legacy: legacy(m), reran: m.Runs > 1 || legacy(m) && m.LastStarted.After(m.StartedAt)}
	if !m.EndedAt.IsZero() && !m.LastStarted.After(m.EndedAt) {
		b.lastEnd, b.lastSpan = m.EndedAt, m.EndedAt.Sub(m.LastStarted)
	}
	return b
}

// end is when the brief left the version understood: the kept time, else the first brief written after every other
// step ended. A brief written before them that ran again ends at its latest run, or for a legacy mark, whose runs
// were not kept, at the other steps' end plus the length of a brief run.
func (b briefRuns) end(first Row, last time.Time) (time.Time, bool) {
	switch {
	case first.State != StateDone:
		return time.Time{}, false
	case !b.closed.IsZero():
		return b.closed, true
	case !first.EndedAt.Before(last):
		return first.EndedAt, true
	case !b.reran:
		return time.Time{}, false
	case b.legacy && !b.lastEnd.IsZero():
		return last.Add(b.lastSpan), true
	case !b.lastEnd.Before(last) && !b.lastEnd.IsZero():
		return b.lastEnd, true
	}
	return time.Time{}, false
}

func cmpJoin(a, b string) string {
	if a == "" {
		return b
	}
	return a + " " + b
}

func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// mergeCosts fills a step's times from its Glue runs: the earliest reservation or start and the latest end.
func mergeCosts(m Mark, costs []dataset.StepCost, names []string) (Mark, bool) {
	for i := range costs {
		c := &costs[i]
		if !slices.Contains(names, c.Step) {
			continue
		}
		start := c.StartedAt
		if start.IsZero() {
			start = c.ReservedAt
		}
		if m.StartedAt.IsZero() || !start.IsZero() && start.Before(m.StartedAt) {
			m.StartedAt = start
		}
		if start.After(m.LastStarted) {
			m.LastStarted = start
		}
		if c.EndedAt.After(m.EndedAt) {
			m.EndedAt = c.EndedAt
		}
	}
	return m, !m.StartedAt.IsZero()
}

func toRow(def stepDef, m Mark, now time.Time) Row {
	r := Row{Step: def.step, Name: def.name, Trigger: m.Trigger, Outcome: m.Outcome, StartedAt: m.StartedAt, EndedAt: m.EndedAt, State: StateDone}
	if m.EndedAt.IsZero() || m.LastStarted.After(m.EndedAt) {
		r.State, r.EndedAt = StateRunning, time.Time{}
	}
	end := r.EndedAt
	if end.IsZero() {
		end = now
	}
	r.Seconds = int(max(0, end.Sub(r.StartedAt).Seconds()))
	return r
}

// addWaiting adds the accept row of a ready version whose reading no one accepted: CEAP was not sure of it.
func (t *Timeline) addWaiting(d dataset.Dataset) {
	if d.Status != dataset.StatusReady || d.Schema.Status == dataset.SchemaConfirmed || d.Schema.Status == "" || d.Schema.Status == dataset.SchemaNone {
		return
	}
	t.Waiting = "CEAP was not sure how to read the columns, so a person confirms them on the Columns tab"
	at := slices.IndexFunc(t.Rows, func(r Row) bool { return r.Step == StepChecks })
	if at < 0 {
		at = len(t.Rows)
	}
	t.Rows = slices.Insert(t.Rows, at, Row{Step: StepAccept, Name: "Accept the reading", Trigger: TriggerPerson, State: StateWaiting})
}

// failedRow is the step that stopped: the running one, else the one that started last, not counting the upload and the
// rows the brief does not wait for.
func failedRow(rows []Row) int {
	if at := slices.IndexFunc(rows, func(r Row) bool { return r.State == StateRunning }); at >= 0 {
		return at
	}
	at := len(rows) - 1
	for i := range rows {
		r := &rows[i]
		if r.Step == StepUpload || slices.Contains(aside, r.Step) {
			continue
		}
		if at == len(rows)-1 || !r.StartedAt.Before(rows[at].StartedAt) {
			at = i
		}
	}
	return at
}

// aside are rows the brief does not wait for: a person's correction, and the first model, which learns after it.
var aside = []string{StepCorrect, StepModel}

// finish sets the state and the time: understood once the brief was written after every other step ended, and after
// the models ran when the summary table was built, since a built table starts them. A version kept as understood
// stays so while a step runs again, such as a model the sweep runs once more.
func (t *Timeline) finish(now time.Time) {
	var brief Row
	var last time.Time
	running, cube, models := false, false, false
	for i := range t.Rows {
		r := &t.Rows[i]
		cube = cube || r.Step == StepCube && r.State == StateDone
		models = models || r.Step == StepModels
		switch {
		case r.Step == StepBrief:
			brief = *r
		case slices.Contains(aside, r.Step):
		case r.State == StateRunning:
			running = true
		case r.EndedAt.After(last):
			last = r.EndedAt
		}
	}
	end := now
	switch {
	case t.Waiting != "":
		t.State = WaitingFor
	case !t.brief.closed.IsZero() && brief.State == StateDone:
		t.State, t.UnderstoodAt, end = Understood, t.brief.closed, t.brief.closed
	default:
		t.State = Working
		if at, ok := t.brief.end(brief, last); ok && !running && (models || !cube) {
			t.State, t.UnderstoodAt, end = Understood, at, at
		}
	}
	if !t.UploadedAt.IsZero() {
		t.Seconds = int(max(0, end.Sub(t.UploadedAt).Seconds()))
	}
}

package timeline

import (
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var t0 = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

func uploaded() dataset.Dataset {
	return dataset.Dataset{ID: "taxi", Version: 1, Status: dataset.StatusReady, CreatedAt: t0, FlowStartedAt: at(1),
		Schema: dataset.Schema{Status: dataset.SchemaConfirmed, ConfirmedBy: dataset.ReadByCEAP},
		Costs: []dataset.StepCost{
			{Step: "ingest", ReservedAt: at(1), StartedAt: at(2), EndedAt: at(5)},
			{Step: "profile", StartedAt: at(5), EndedAt: at(7)},
			{Step: "cube", StartedAt: at(9), EndedAt: at(14)},
			{Step: "find-forecast", StartedAt: at(16), EndedAt: at(25)},
		}}
}

func mark(step, trigger string, start, end int) Mark {
	m := Mark{Step: step, Trigger: trigger, StartedAt: at(start), LastStarted: at(start)}
	if end >= 0 {
		m.EndedAt = at(end)
	}
	return m
}

func stepsOf(t Timeline) []string {
	out := make([]string, len(t.Rows))
	for i := range t.Rows {
		out[i] = t.Rows[i].Step
	}
	return out
}

func TestBuildIsUnderstoodWhenTheBriefFollowsTheModels(t *testing.T) {
	marks := []Mark{mark(StepReading, TriggerEvent, 7, 8), mark(StepAccept, TriggerCEAP, 8, 8), mark(StepBrief, TriggerEvent, 30, 31),
		mark(StepModels, TriggerEvent, 15, 29), mark(StepModel, TriggerEvent, 30, -1)}
	got := Build(uploaded(), marks, at(60))
	want := []string{StepUpload, StepIngest, StepProfile, StepReading, StepAccept, StepCube, StepModels, StepForecast, StepModel, StepBrief}
	if !slices.Equal(stepsOf(got), want) {
		t.Fatalf("rows %v", stepsOf(got))
	}
	if got.State != Understood || got.Seconds != 31*60 || !got.UnderstoodAt.Equal(at(31)) {
		t.Fatalf("state %s %d %v", got.State, got.Seconds, got.UnderstoodAt)
	}
	if r := got.Rows[1]; r.Trigger != TriggerUpload || r.Seconds != 180 {
		t.Fatalf("the load inherits the upload trigger and its Glue times: %+v", r)
	}
	if r := got.Rows[7]; r.Trigger != TriggerEvent || r.Name != "Forecast" {
		t.Fatalf("a finder inherits the models trigger: %+v", r)
	}
}

func TestBuildStillWorksUntilTheModelsRanAfterABuiltTable(t *testing.T) {
	got := Build(uploaded(), []Mark{mark(StepBrief, TriggerEvent, 15, 16)}, at(20))
	if got.State != Working || got.Seconds != 20*60 {
		t.Fatalf("a brief before the models is not the end: %s", got.State)
	}
	got = Build(uploaded(), []Mark{mark(StepModels, TriggerSchedule, 15, -1), mark(StepBrief, TriggerEvent, 15, 16)}, at(20))
	if got.State != Working || got.Rows[slices.Index(stepsOf(got), StepModels)].State != StateRunning {
		t.Fatalf("running models: %s %+v", got.State, got.Rows)
	}
}

func TestBuildShowsAReadingThatWaitsForAPerson(t *testing.T) {
	d := uploaded()
	d.Schema = dataset.Schema{Status: dataset.SchemaProposed, Source: dataset.SourceRules}
	d.Costs = d.Costs[:2]
	got := Build(d, []Mark{mark(StepReading, TriggerEvent, 7, 8)}, at(90))
	if got.State != WaitingFor || got.Waiting == "" || got.Seconds != 90*60 {
		t.Fatalf("state %+v", got)
	}
	if r := got.Rows[len(got.Rows)-1]; r.Step != StepAccept || r.State != StateWaiting || r.Trigger != TriggerPerson {
		t.Fatalf("accept row %+v", r)
	}
}

func TestBuildKeepsTheFirstRunOfAStepRunningAgain(t *testing.T) {
	m := mark(StepCube, TriggerPerson, 9, 14)
	m.LastStarted = at(40)
	got := Build(uploaded(), []Mark{m}, at(45))
	i := slices.Index(stepsOf(got), StepCube)
	if r := got.Rows[i]; r.State != StateDone || r.Trigger != TriggerPerson || !r.StartedAt.Equal(at(9)) || r.Outcome != "Ran again since; running again now." {
		t.Fatalf("cube %+v", r)
	}
}

func counted(step string, start, end, runs, firstEnd int) Mark {
	m := mark(step, TriggerEvent, start, end)
	m.FirstBegun, m.Runs = m.StartedAt, runs
	if firstEnd >= 0 {
		m.FirstEnded = at(firstEnd)
	}
	return m
}

func TestBuildClosesAtTheFirstBriefAndCountsLaterBriefsAsReruns(t *testing.T) {
	brief := counted(StepBrief, 30, 31, 4, 31)
	brief.LastStarted, brief.EndedAt = at(150), at(151)
	marks := []Mark{mark(StepReading, TriggerEvent, 7, 8), mark(StepModels, TriggerEvent, 15, 29), brief}
	got := Build(uploaded(), marks, at(200))
	if got.State != Understood || !got.UnderstoodAt.Equal(at(31)) || got.Seconds != 31*60 {
		t.Fatalf("state %s %v %d", got.State, got.UnderstoodAt, got.Seconds)
	}
	r := got.Rows[slices.Index(stepsOf(got), StepBrief)]
	if !r.EndedAt.Equal(at(31)) || r.Seconds != 60 || r.Outcome != "Ran again 3 times since; the last run ended 20 Dec 12:31 UTC." {
		t.Fatalf("brief %+v", r)
	}
}

func TestBuildKeepsTheClosedTimeOfABriefWrittenBeforeTheModelsEnded(t *testing.T) {
	brief := counted(StepBrief, 10, 11, 3, 11)
	brief.LastStarted, brief.EndedAt = at(150), at(151)
	marks := []Mark{mark(StepModels, TriggerEvent, 15, 29), brief}
	if got := Build(uploaded(), marks, at(200)); got.State != Understood || !got.UnderstoodAt.Equal(at(151)) {
		t.Fatalf("before it is kept the latest brief closes it: %s %v", got.State, got.UnderstoodAt)
	}
	brief.UnderstoodAt = at(33)
	marks[1] = brief
	if got := Build(uploaded(), marks, at(200)); got.State != Understood || !got.UnderstoodAt.Equal(at(33)) || got.Seconds != 33*60 {
		t.Fatalf("the kept time closes it: %s %v %d", got.State, got.UnderstoodAt, got.Seconds)
	}
}

func TestBuildReadsTheFirstBriefOfALegacyMarkFromItsTimes(t *testing.T) {
	brief := mark(StepBrief, TriggerEvent, 30, 31)
	brief.LastStarted, brief.EndedAt = at(150), at(150).Add(3*time.Second)
	marks := []Mark{mark(StepModels, TriggerEvent, 15, 29), brief}
	got := Build(uploaded(), marks, at(200))
	if got.State != Understood || !got.UnderstoodAt.Equal(at(30).Add(3*time.Second)) {
		t.Fatalf("state %s %v", got.State, got.UnderstoodAt)
	}
	early := mark(StepBrief, TriggerEvent, 10, -1)
	early.LastStarted, early.EndedAt = at(150), at(150).Add(3*time.Second)
	marks[1] = early
	if got := Build(uploaded(), marks, at(200)); !got.UnderstoodAt.Equal(at(29).Add(3 * time.Second)) {
		t.Fatalf("a legacy brief written before the models closes at their end plus one brief: %v", got.UnderstoodAt)
	}
}

func TestBuildStartsAnAppendDatasetAtTheRunThatLoadedIt(t *testing.T) {
	d := uploaded()
	d.Kind, d.Runs, d.FlowStartedAt = dataset.KindAppend, 2, at(-60)
	d.CreatedAt = at(-75)
	marks := []Mark{mark(StepModels, TriggerEvent, 15, 29), mark(StepBrief, TriggerEvent, 30, 31)}
	got := Build(d, marks, at(60))
	if !got.UploadedAt.Equal(at(1)) || got.Seconds != 30*60 {
		t.Fatalf("clock from %v, %d s", got.UploadedAt, got.Seconds)
	}
	if r := got.Rows[0]; r.Step != StepUpload || r.Seconds != 0 || r.State != StateDone {
		t.Fatalf("upload %+v", r)
	}
	d.Runs = 1
	if got := Build(d, marks, at(60)); !got.UploadedAt.Equal(at(-75)) {
		t.Fatalf("a first run keeps the upload: %v", got.UploadedAt)
	}
}

func TestBuildSaysAFailedLoadStopped(t *testing.T) {
	d := dataset.Dataset{ID: "taxi", Version: 1, Status: dataset.StatusFailed, Reason: "the table exists", CreatedAt: t0, FlowStartedAt: at(1),
		Costs: []dataset.StepCost{{Step: "ingest", ReservedAt: at(1), StartedAt: at(2), EndedAt: at(5)}}}
	got := Build(d, nil, at(60))
	if got.State != Failed || got.Failure != "the table exists" || got.Seconds != 5*60 {
		t.Fatalf("state %s %q %d", got.State, got.Failure, got.Seconds)
	}
	if r := got.Rows[1]; r.Step != StepIngest || r.State != StateFailed || r.Seconds != 180 {
		t.Fatalf("the load is the step that stopped: %+v", r)
	}
	if got.Rows[0].State != StateDone {
		t.Fatalf("the upload stays done: %+v", got.Rows[0])
	}
}

func TestBuildMarksTheRunningStepOfAFailedVersion(t *testing.T) {
	d := uploaded()
	d.Status, d.UpdatedAt = dataset.StatusFailed, at(20)
	got := Build(d, []Mark{mark(StepModels, TriggerEvent, 15, -1)}, at(60))
	at := slices.IndexFunc(got.Rows, func(r Row) bool { return r.State == StateFailed })
	if got.State != Failed || at < 0 || got.Rows[at].Step != StepModels || got.Seconds != 20*60 {
		t.Fatalf("state %s rows %+v seconds %d", got.State, got.Rows, got.Seconds)
	}
}

// Online retail, after the sweep ran a failed forecast once more: the version stays understood at its kept time while
// the models run again.
func TestBuildKeepsAnUnderstoodVersionUnderstoodWhileAStepRunsAgain(t *testing.T) {
	brief := counted(StepBrief, 30, 31, 2, 31)
	brief.UnderstoodAt = at(31)
	models := mark(StepModels, TriggerEvent, 15, 29)
	models.LastStarted = at(500)
	got := Build(uploaded(), []Mark{models, brief}, at(505))
	if got.State != Understood || !got.UnderstoodAt.Equal(at(31)) || got.Seconds != 31*60 {
		t.Fatalf("state %s %v %d", got.State, got.UnderstoodAt, got.Seconds)
	}
}

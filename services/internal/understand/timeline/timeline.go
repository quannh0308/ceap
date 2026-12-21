// Package timeline records when each understanding step of a dataset version starts and ends, and what started it,
// so a reader can see how long CEAP took on its own from the upload to the written brief.
package timeline

import (
	"context"
	"time"
)

// Triggers say what started a step.
const (
	TriggerUpload   = "upload"
	TriggerEvent    = "event"
	TriggerSchedule = "schedule"
	TriggerSweep    = "sweep"
	TriggerPerson   = "person"
	TriggerCEAP     = "ceap"
)

// Steps of the path from the upload to the written brief, in the order they run.
const (
	StepUpload    = "upload"
	StepIngest    = "ingest"
	StepProfile   = "profile"
	StepReading   = "reading"
	StepAccept    = "accept"
	StepCorrect   = "correct"
	StepChecks    = "checks"
	StepAnomaly   = "anomaly"
	StepCube      = "cube"
	StepStory     = "story"
	StepQuestions = "questions"
	StepModels    = "models"
	StepProfiles  = "profiles"
	StepForecast  = "find-forecast"
	StepSegments  = "find-segments"
	StepAnomalies = "find-anomalies"
	StepChanges   = "find-changes"
	StepAnalyst   = "analyst"
	StepIdeas     = "hypotheses"
	StepActions   = "actions"
	StepModel     = "first-model"
	StepBrief     = "brief"
)

// Mark is what was recorded of one step of one version: the first start, the latest start and end, and its trigger.
// FirstBegun, FirstEnded and Runs are kept since runs were counted: FirstBegun equals StartedAt only then, so a mark
// written before reads its first run from its times. UnderstoodAt is kept once on the brief, at the first brief that
// left the version understood.
type Mark struct {
	Step                   string
	Trigger                string
	StartedAt, LastStarted time.Time
	EndedAt                time.Time
	Outcome                string
	FirstBegun, FirstEnded time.Time
	Runs                   int
	UnderstoodAt           time.Time
}

// Closer keeps the time a version was first understood, once, so a later brief reads as a rerun.
type Closer interface {
	Close(ctx context.Context, dataset string, version int, at time.Time) error
}

// Recorder keeps the marks of a version. Begin keeps the first start and trigger of a step and moves its latest
// start; Finish keeps its latest end and outcome.
type Recorder interface {
	Begin(ctx context.Context, dataset string, version int, step, trigger string, at time.Time) error
	Finish(ctx context.Context, dataset string, version int, step, outcome string, at time.Time) error
	ReadMarks(ctx context.Context, dataset string, version int) ([]Mark, error)
}

// Point records a step that starts and ends at once, such as CEAP accepting its own reading.
func Point(ctx context.Context, r Recorder, dataset string, version int, step, trigger, outcome string, at time.Time) error {
	if r == nil {
		return nil
	}
	if err := r.Begin(ctx, dataset, version, step, trigger, at); err != nil {
		return err
	}
	return r.Finish(ctx, dataset, version, step, outcome, at)
}

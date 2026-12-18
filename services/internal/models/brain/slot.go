package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	KindSlot   = "slot"
	ModeJudge  = "judge"
	ModeScore  = "score"
	SlotPrefix = "SLOT#"
	LeakCuts   = 3
	CutShare   = 0.85
)

// SlotKey keeps the latest slot run of one app on one outcome.
func SlotKey(name, appID string) string { return SlotPrefix + name + "#" + appID }

// Slot names the app that replaces one stage of an outcome in a run, with its manifest stage and the person's config.
type Slot struct {
	App                 string            `json:"app"`
	Stage               string            `json:"stage"`
	Output              string            `json:"output,omitempty"`
	RowsPerWorkerSecond int64             `json:"rowsPerWorkerSecond"`
	Config              map[string]string `json:"config"`
}

// SlotRunner starts the slot workflow: slot input copy, the app under the slot role, the checks, the judge and the drop.
type SlotRunner interface {
	StartSlot(ctx context.Context, run LearnRun) error
}

// SlotRefusedError is a slot run CEAP will not start, with why.
type SlotRefusedError struct{ Reason string }

func (e *SlotRefusedError) Error() string { return e.Reason }

// SizeSlot sizes the three gated Glue steps of a slot run from the rows of the outcome's table.
// A features app runs four times (the full input and three cuts); a model app reads the sample and the test window once.
func SizeSlot(rows, positives int64, features int, s Slot) map[string]Step {
	learn := SizeOutcome(rows, positives, features, ModeFull)
	copyRows := float64(rows) * (1 + LeakCuts*CutShare)
	appRows := copyRows
	if s.Stage == app.StageModel {
		copyRows = 0.2*float64(rows) + float64(min(MaxSampleRows, 21*positives))
		appRows = copyRows
	}
	copyWorkers := clampWorkers(int64(copyRows), FeatureRowsPerWorkerSecond*600, 20)
	appWorkers := clampWorkers(int64(appRows), s.RowsPerWorkerSecond*600, 10)
	appMinutes := StartMinutes + appRows/float64(int64(appWorkers)*s.RowsPerWorkerSecond)/60
	judge := learn["learn"]
	judge.Minutes = 2*judge.Minutes + int(math.Ceil(2*(StartMinutes+0.2*float64(rows)/float64(int64(judge.Workers)*2*ScoreRowsPerWorkerSecond)/60)))
	return map[string]Step{
		"input": {Workers: copyWorkers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * (StartMinutes + copyRows/float64(int64(copyWorkers)*FeatureRowsPerWorkerSecond)/60)))},
		"app":   {Workers: appWorkers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * appMinutes))},
		"judge": judge,
	}
}

// SizeSlotScore sizes a slot run that scores one new version through a features-app champion: one copy, one app run, one score.
func SizeSlotScore(rows int64, s Slot) map[string]Step {
	perWorker := s.RowsPerWorkerSecond
	if perWorker <= 0 {
		perWorker = FeatureRowsPerWorkerSecond
	}
	copyWorkers := clampWorkers(rows, FeatureRowsPerWorkerSecond*600, 20)
	appWorkers := clampWorkers(rows, perWorker*600, 10)
	score := SizeScore(rows)["score"]
	score.Minutes *= 2
	return map[string]Step{
		"input": {Workers: copyWorkers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * (StartMinutes + 2*float64(rows)/float64(int64(copyWorkers)*FeatureRowsPerWorkerSecond)/60)))},
		"app":   {Workers: appWorkers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * (StartMinutes + float64(rows)/float64(int64(appWorkers)*perWorker)/60)))},
		"judge": score,
	}
}

// startSlotScore runs the champion's features app on the new version through the slot workflow, then scores it.
// A champion promoted before its app config was kept cannot run the app, so the score record says why.
func startSlotScore(ctx context.Context, b home.BlobStore, r Runner, dataset string, spec Spec, rows int64, record string, s Slot, now time.Time) error {
	slots, ok := r.(SlotRunner)
	reason := ""
	switch {
	case !ok:
		reason = "this stage has no slot workflow, so the features app " + s.App + " cannot build the new version's features"
	case s.Config == nil:
		reason = "the champion's features come from the app " + s.App + ", but its config was not kept; judge the app again so new versions score on their own"
	}
	if reason != "" {
		body, err := json.Marshal(map[string]string{"state": "refused", "reason": reason})
		if err != nil {
			return err
		}
		return b.PutBlob(ctx, Key(dataset), record, body, now)
	}
	run, err := OutcomeRun(dataset, spec, ModeScore, rows, 0)
	if err != nil {
		return err
	}
	run.Kind, run.Record, run.Slot, run.Steps = KindSlot, record, &s, SizeSlotScore(rows, s)
	return slots.StartSlot(ctx, run)
}

// StartSlot starts one slot run of an app on an accepted outcome that has a champion to beat.
func StartSlot(ctx context.Context, b home.BlobStore, r SlotRunner, f home.Family, name string, m *app.Manifest, stage string, config map[string]string, now time.Time) error {
	st, ok, err := ReadOutcome(ctx, b, f.ID, name)
	if err != nil {
		return err
	}
	var spec Spec
	if !ok || json.Unmarshal(st.Spec, &spec) != nil {
		return &SlotRefusedError{Reason: "the outcome " + name + " is not accepted"}
	}
	if len(st.Champion) == 0 {
		return &SlotRefusedError{Reason: "the outcome " + name + " has no champion of the default stage to judge the app against"}
	}
	s, ok := m.FindStage(stage, "column")
	if !ok {
		return &SlotRefusedError{Reason: fmt.Sprintf("the app %s does not provide the %s stage for a column outcome", m.App, stage)}
	}
	for _, k := range m.Config {
		if k.Required && config[k.Key] == "" {
			return &SlotRefusedError{Reason: fmt.Sprintf("the app %s needs the config value %s", m.App, k.Key)}
		}
	}
	rows := pinChampionVersion(st, &spec, f.Table(spec.Label.Table))
	slot := Slot{App: m.App, Stage: stage, Output: s.Output, RowsPerWorkerSecond: s.Cost.RowsPerWorkerSecond, Config: config}
	if slot.Config == nil {
		slot.Config = map[string]string{}
	}
	run, err := OutcomeRun(f.ID, spec, ModeJudge, rows, championPositives(st, rows))
	if err != nil {
		return err
	}
	run.Kind, run.Record, run.Slot = KindSlot, SlotKey(name, m.App), &slot
	run.Steps = SizeSlot(rows, championPositives(st, rows), spec.FeatureCount(), slot)
	body, err := json.Marshal(map[string]any{"state": "running", "app": m.App, "stage": stage, "startedAt": now.UTC().Format(time.RFC3339), "estimateUsd": RunUSD(run.Steps)})
	if err != nil {
		return err
	}
	if err := b.PutBlob(ctx, Key(f.ID), run.Record, body, now); err != nil {
		return err
	}
	return r.StartSlot(ctx, run)
}

// pinChampionVersion judges the app on the version the champion learned from, so the default it is judged against
// learns on the same rows; with no recorded version it takes the newest. It returns the rows of that version.
func pinChampionVersion(st OutcomeState, spec *Spec, t business.Table) int64 {
	var c struct {
		DataVersion int                         `json:"dataVersion"`
		Counts      map[string]map[string]int64 `json:"counts"`
	}
	if json.Unmarshal(st.Champion, &c) != nil || c.DataVersion == 0 || len(c.Counts) == 0 {
		spec.Label.Version = t.Version
		return t.Rows
	}
	spec.Label.Version = c.DataVersion
	n := int64(0)
	for _, w := range c.Counts {
		n += w["positives"] + w["negatives"]
	}
	return n
}

// positivesOf reads the positives from the champion's window counts, or sizes for the largest sample.
func championPositives(st OutcomeState, rows int64) int64 {
	var c struct {
		Counts map[string]map[string]int64 `json:"counts"`
	}
	if json.Unmarshal(st.Champion, &c) != nil || len(c.Counts) == 0 {
		return rows
	}
	n := int64(0)
	for _, w := range c.Counts {
		n += w["positives"]
	}
	return n
}

package brain

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	ModeFull      = "full"
	ModeFirst     = "first"
	ModeCount     = "count"
	KindShop      = "shop"
	KindOutcome   = "outcome"
	FirstCapUSD   = 0.50
	WorkerG1X     = "G.1X"
	WorkerG2X     = "G.2X"
	ClassFlex     = "FLEX"
	OutcomePrefix = "OUTCOME#"
	AcceptPrefix  = "ACCEPTED#"
	// Rates measured in 44c.0 on dev: the history window pass and the test scoring per worker second, one fit at the
	// largest sample, and the start, judge and bootstrap minutes around them.
	FeatureRowsPerWorkerSecond = 20_000
	ScoreRowsPerWorkerSecond   = 20_000
	FitSeconds                 = 720
	MaxSampleRows              = 5_000_000
	StartMinutes               = 3
	JudgeMinutes               = 2
)

var ErrClaimed = errors.New("a first model already ran for this outcome and version")

// Step is one sized Glue run of a learn workflow.
type Step struct {
	Workers    int    `json:"workers"`
	WorkerType string `json:"workerType"`
	Minutes    int    `json:"minutes"`
	Class      string `json:"class,omitempty"`
}

// LearnRun is the input of the brainlearn workflow: a shop plan, or one outcome spec in a mode, with its sized steps.
type LearnRun struct {
	Dataset string          `json:"dataset"`
	Kind    string          `json:"kind"`
	Mode    string          `json:"mode"`
	Plan    json.RawMessage `json:"plan,omitempty"`
	Spec    json.RawMessage `json:"spec,omitempty"`
	Name    string          `json:"name,omitempty"`
	Rows    int64           `json:"rows"`
	CapUSD  float64         `json:"capUsd,omitempty"`
	Record  string          `json:"record,omitempty"`
	Steps   map[string]Step `json:"steps"`
	Slot    *Slot           `json:"slot,omitempty"`
}

// Runner starts the brainlearn and outcomescore workflows.
type Runner interface {
	StartLearn(ctx context.Context, run LearnRun) error
	StartScore(ctx context.Context, run LearnRun) error
}

// Claimer creates an item only when it is absent, so one first model runs per outcome and version.
type Claimer interface {
	CreateBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) (bool, error)
}

func FirstKey(name string, version int) string { return fmt.Sprintf("FIRST#%s#%d", name, version) }

// SizeOutcome sizes an outcome run from its rows and positives with the 44c.0 rates; a first model is one Flex step that fits its cap.
func SizeOutcome(rows, positives int64, features int, mode string) map[string]Step {
	ratio, fits := 21.0, 8
	if mode != ModeFull {
		ratio, fits = 6, 1
	}
	sample := min(float64(MaxSampleRows), ratio*0.8*float64(positives))
	fitMin := float64(fits) * FitSeconds * sample / MaxSampleRows * float64(min(features, MaxFeatures)) / MaxFeatures / 60
	workers := clampWorkers(rows, FeatureRowsPerWorkerSecond*600, 20)
	featureMin := float64(rows) / float64(workers*FeatureRowsPerWorkerSecond) / 60
	testMin := 0.2 * float64(rows) / float64(workers*ScoreRowsPerWorkerSecond) / 60
	if mode != ModeFull {
		expected := StartMinutes + featureMin + fitMin + testMin + JudgeMinutes
		return map[string]Step{"all": capped(Step{Workers: workers, WorkerType: WorkerG1X, Class: ClassFlex}, expected, FirstCapUSD)}
	}
	learn := clampWorkers(rows/5, 2*ScoreRowsPerWorkerSecond*600, 10)
	learnMin := StartMinutes + fitMin + 0.2*float64(rows)/float64(learn*2*ScoreRowsPerWorkerSecond)/60 + JudgeMinutes
	return map[string]Step{
		"features": {Workers: workers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * (StartMinutes + featureMin)))},
		"learn":    {Workers: learn, WorkerType: WorkerG2X, Minutes: int(math.Ceil(2*learnMin + fitMin*0.2))},
	}
}

// capped gives a step twice its expected minutes, or less to fit the cap while keeping a fifth over the expected time.
func capped(s Step, expected, limit float64) Step {
	s.Minutes = int(math.Ceil(2 * expected))
	room := int(math.Floor(limit / StepUSD(Step{Workers: s.Workers, WorkerType: s.WorkerType, Class: s.Class, Minutes: 60})))
	if StepUSD(s) > limit && room >= int(math.Ceil(1.2*expected)) {
		s.Minutes = room
	}
	return s
}

func clampWorkers(rows, perWorker int64, most int) int {
	return int(max(2, min(int64(most), (rows+perWorker-1)/perWorker)))
}

// StepUSD is the largest cost of a step: its workers for its whole timeout.
func StepUSD(s Step) float64 {
	dpu := 1.0
	if s.WorkerType == WorkerG2X {
		dpu = 2
	}
	price := GlueDPUHourUSD
	if s.Class == ClassFlex {
		price = 0.29
	}
	return float64(s.Workers) * dpu * float64(s.Minutes) / 60 * price
}

// RunUSD is the largest cost of a run.
func RunUSD(steps map[string]Step) float64 {
	total := 0.0
	for _, s := range steps {
		total += StepUSD(s)
	}
	return math.Round(total*100) / 100
}

// MeetsBar says whether a label has the positives a run could pass: 500 in train and 100 in test at the least.
func MeetsBar(l business.Label) bool {
	return l.Positives >= MinTrainCount+MinTestPositives && l.Rows-l.Positives >= MinTrainCount
}

// StartFirst claims FIRST#<outcome>#<version> and starts the capped first model, or only its window counts when auto-train is off.
func StartFirst(ctx context.Context, c Claimer, r Runner, f home.Family, l business.Label, mode string, now time.Time) (bool, error) {
	spec := LabelSpec(f, l)
	if reason := spec.Check(f.Table(l.Dataset), 0); reason != "" || !MeetsBar(l) {
		return false, nil
	}
	sk := FirstKey(spec.Name, spec.Label.Version)
	body, err := json.Marshal(map[string]any{"state": "running", "mode": mode, "startedAt": now.UTC().Format(time.RFC3339), "capUsd": FirstCapUSD})
	if err != nil {
		return false, err
	}
	created, err := c.CreateBlob(ctx, Key(f.ID), sk, body, now)
	if err != nil || !created {
		return false, err
	}
	run, err := OutcomeRun(f.ID, spec, mode, f.Table(l.Dataset).Rows, l.Positives)
	if err != nil {
		return false, err
	}
	run.CapUSD, run.Record = FirstCapUSD, sk
	return true, r.StartLearn(ctx, run)
}

// OutcomeRun is the workflow input of one outcome spec.
func OutcomeRun(dataset string, spec Spec, mode string, rows, positives int64) (LearnRun, error) {
	raw, err := json.Marshal(spec)
	if err != nil {
		return LearnRun{}, fmt.Errorf("encode the spec of %s: %w", spec.Name, err)
	}
	return LearnRun{Dataset: dataset, Kind: KindOutcome, Mode: mode, Spec: raw, Name: spec.Name, Rows: rows,
		Record: OutcomePrefix + spec.Name, Steps: SizeOutcome(rows, positives, spec.FeatureCount(), mode)}, nil
}

// OutcomeCard is what the brain job wrote for one outcome run: the window counts, the judge numbers, the rule and the cost.
type OutcomeCard struct {
	State       string                    `json:"state"`
	Reason      string                    `json:"reason,omitempty"`
	Mode        string                    `json:"mode,omitempty"`
	Counts      map[string]map[string]int `json:"counts,omitempty"`
	Cuts        []float64                 `json:"cuts,omitempty"`
	Leakage     []string                  `json:"leakage,omitempty"`
	Suspected   []map[string]any          `json:"suspected,omitempty"`
	Features    []string                  `json:"features,omitempty"`
	Drivers     []Driver                  `json:"drivers,omitempty"`
	Judge       map[string]any            `json:"judge,omitempty"`
	Rule        string                    `json:"rule,omitempty"`
	Sample      map[string]int64          `json:"sample,omitempty"`
	TestRows    int64                     `json:"testRows,omitempty"`
	Seconds     float64                   `json:"seconds,omitempty"`
	ModelURI    string                    `json:"modelUri,omitempty"`
	Run         string                    `json:"run,omitempty"`
	TrainedAt   string                    `json:"trainedAt,omitempty"`
	DataVersion int                       `json:"dataVersion,omitempty"`
	CapUSD      float64                   `json:"capUsd,omitempty"`
	CostUSD     *float64                  `json:"costUsd,omitempty"`
	Estimate    float64                   `json:"estimateUsd,omitempty"`
	StartedAt   string                    `json:"startedAt,omitempty"`
	Model       json.RawMessage           `json:"model,omitempty"`
	Spec        json.RawMessage           `json:"spec,omitempty"`
}

// OutcomeState is the stored state of one accepted or learned outcome: its spec, last run and champion.
type OutcomeState struct {
	Spec     json.RawMessage `json:"spec,omitempty"`
	Latest   *OutcomeCard    `json:"latest,omitempty"`
	Champion json.RawMessage `json:"champion,omitempty"`
	Scores   json.RawMessage `json:"scores,omitempty"`
	Accepted string          `json:"acceptedAt,omitempty"`
}

func ReadCard(ctx context.Context, b home.BlobStore, id, sk string) (*OutcomeCard, error) {
	body, ok, err := b.GetBlob(ctx, Key(id), sk)
	if err != nil || !ok {
		return nil, err
	}
	var c OutcomeCard
	if err := json.Unmarshal(body, &c); err != nil {
		return nil, fmt.Errorf("decode %s of %s: %w", sk, id, err)
	}
	return &c, nil
}

func ReadOutcome(ctx context.Context, b home.BlobStore, id, name string) (OutcomeState, bool, error) {
	body, ok, err := b.GetBlob(ctx, Key(id), OutcomePrefix+name)
	if err != nil || !ok {
		return OutcomeState{}, false, err
	}
	var s OutcomeState
	if err := json.Unmarshal(body, &s); err != nil {
		return OutcomeState{}, false, fmt.Errorf("decode the outcome %s of %s: %w", name, id, err)
	}
	return s, true, nil
}

func WriteOutcome(ctx context.Context, b home.BlobStore, id, name string, s OutcomeState, now time.Time) error {
	body, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode the outcome %s of %s: %w", name, id, err)
	}
	return b.PutBlob(ctx, Key(id), OutcomePrefix+name, body, now)
}

// Accept records a person's Accept: a passed first model becomes the champion with no retrain, else the gated baseline run starts.
func Accept(ctx context.Context, b home.BlobStore, r Runner, f home.Family, l business.Label, now time.Time) (OutcomeState, error) {
	spec := LabelSpec(f, l)
	if reason := spec.Check(f.Table(l.Dataset), 0); reason != "" {
		return OutcomeState{}, &RefusedError{Reason: reason}
	}
	first, err := ReadCard(ctx, b, f.ID, FirstKey(spec.Name, spec.Label.Version))
	if err != nil {
		return OutcomeState{}, err
	}
	if first == nil || first.State != "passed" || len(first.Model) == 0 {
		return OutcomeState{}, LearnSpec(ctx, b, r, f.ID, spec, f.Table(l.Dataset).Rows, l.Positives, now)
	}
	st, _, err := ReadOutcome(ctx, b, f.ID, spec.Name)
	if err != nil {
		return OutcomeState{}, err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return OutcomeState{}, err
	}
	st.Spec, st.Accepted, st.Champion, st.Latest = raw, now.UTC().Format(time.RFC3339), first.Model, first
	if err := WriteOutcome(ctx, b, f.ID, spec.Name, st, now); err != nil {
		return OutcomeState{}, err
	}
	return st, addOutcome(ctx, b, f.ID, spec.Name, now)
}

// RefusedError is a spec CEAP will not learn, with why.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// OutcomesSK keeps the names of a family's accepted outcomes, so the weekly run and the brain page find them.
const OutcomesSK = "OUTCOMES"

func ListOutcomes(ctx context.Context, b home.BlobStore, id string) ([]string, error) {
	if b == nil {
		return nil, nil
	}
	body, ok, err := b.GetBlob(ctx, Key(id), OutcomesSK)
	if err != nil || !ok {
		return nil, err
	}
	var names []string
	if err := json.Unmarshal(body, &names); err != nil {
		return nil, fmt.Errorf("decode the outcomes of %s: %w", id, err)
	}
	return names, nil
}

func addOutcome(ctx context.Context, b home.BlobStore, id, name string, now time.Time) error {
	names, err := ListOutcomes(ctx, b, id)
	if err != nil || slices.Contains(names, name) {
		return err
	}
	body, err := json.Marshal(append(names, name))
	if err != nil {
		return err
	}
	return b.PutBlob(ctx, Key(id), OutcomesSK, body, now)
}

// LearnSpec accepts an outcome spec and starts its gated baseline run.
func LearnSpec(ctx context.Context, b home.BlobStore, r Runner, id string, spec Spec, rows, positives int64, now time.Time) error {
	st, _, err := ReadOutcome(ctx, b, id, spec.Name)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	st.Spec, st.Accepted = raw, now.UTC().Format(time.RFC3339)
	st.Latest = &OutcomeCard{State: "running", Mode: ModeFull, StartedAt: st.Accepted}
	if err := WriteOutcome(ctx, b, id, spec.Name, st, now); err != nil {
		return err
	}
	if err := addOutcome(ctx, b, id, spec.Name, now); err != nil {
		return err
	}
	run, err := OutcomeRun(id, spec, ModeFull, rows, positives)
	if err != nil {
		return err
	}
	return r.StartLearn(ctx, run)
}

// ScoreKey claims one score run per outcome and data version.
func ScoreKey(name string, version int) string { return fmt.Sprintf("SCORE#%s#%d", name, version) }

// SizeScore sizes the features and score steps of a champion's run over every row of the version.
func SizeScore(rows int64) map[string]Step {
	steps := SizeOutcome(rows, 0, 0, ModeFull)
	workers := clampWorkers(rows, ScoreRowsPerWorkerSecond*600, 20)
	return map[string]Step{"features": steps["features"], "score": {Workers: workers, WorkerType: WorkerG1X, Minutes: int(math.Ceil(2 * (StartMinutes + float64(rows)/float64(workers*ScoreRowsPerWorkerSecond)/60 + JudgeMinutes)))}}
}

// StartScore scores an accepted outcome's champion once on each new version of its table, with no person action.
func StartScore(ctx context.Context, b home.BlobStore, c Claimer, r Runner, f home.Family, name string, now time.Time) error {
	st, ok, err := ReadOutcome(ctx, b, f.ID, name)
	if err != nil || !ok || len(st.Champion) == 0 || len(st.Spec) == 0 {
		return err
	}
	var spec Spec
	if err := json.Unmarshal(st.Spec, &spec); err != nil {
		return fmt.Errorf("decode the spec of %s: %w", name, err)
	}
	t := f.Table(spec.Label.Table)
	spec.Label.Version = t.Version
	created, err := c.CreateBlob(ctx, Key(f.ID), ScoreKey(name, t.Version), []byte(`{"state":"running"}`), now)
	if err != nil || !created {
		return err
	}
	var champ struct {
		Stage *Slot `json:"stage"`
	}
	if json.Unmarshal(st.Champion, &champ) == nil && champ.Stage != nil && champ.Stage.Stage == app.StageFeatures {
		return startSlotScore(ctx, b, r, f.ID, spec, t.Rows, ScoreKey(name, t.Version), *champ.Stage, now)
	}
	run, err := OutcomeRun(f.ID, spec, ModeFull, t.Rows, 0)
	if err != nil {
		return err
	}
	run.Steps, run.Record = SizeScore(t.Rows), ScoreKey(name, t.Version)
	return r.StartScore(ctx, run)
}

// DriftKey claims one drift challenger per outcome and scored version.
func DriftKey(name string, version int) string { return fmt.Sprintf("DRIFT#%s#%d", name, version) }

// RelearnOnDrift starts a challenger once when the champion's last scored version drifted; it replaces the champion only by the gate.
func RelearnOnDrift(ctx context.Context, b home.BlobStore, c Claimer, r Runner, f home.Family, name string, now time.Time) (bool, error) {
	st, ok, err := ReadOutcome(ctx, b, f.ID, name)
	if err != nil || !ok || len(st.Champion) == 0 || len(st.Scores) == 0 {
		return false, err
	}
	var scores struct {
		DataVersion int `json:"dataVersion"`
		Drift       struct {
			Flags []string `json:"flags"`
		} `json:"drift"`
	}
	var spec Spec
	if json.Unmarshal(st.Scores, &scores) != nil || len(scores.Drift.Flags) == 0 || json.Unmarshal(st.Spec, &spec) != nil {
		return false, nil
	}
	created, err := c.CreateBlob(ctx, Key(f.ID), DriftKey(name, scores.DataVersion), []byte(`{"state":"running"}`), now)
	if err != nil || !created {
		return false, err
	}
	t := f.Table(spec.Label.Table)
	spec.Label.Version = t.Version
	return true, LearnSpec(ctx, b, r, f.ID, spec, t.Rows, t.Rows, now)
}

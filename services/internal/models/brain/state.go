package brain

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	StateReady       = "ready"
	StateLearning    = "learning"
	StateUnavailable = "unavailable"
	StateNotSetUp    = "not_set_up"
	LatestSK         = "LATEST"
	IndexPK          = "BRAIN#INDEX"
	IndexSK          = "FAMILIES"
	RelearnAfter     = 90 * time.Minute
	GlueDPUHourUSD   = 0.44
	ShopRecord       = "LEARNRUN#shop"
	DeciderModel     = "model"
	DeciderRule      = "rule"
)

// Driver is one feature with its share of the model's gain and the way it moves the prediction.
type Driver struct {
	Feature   string  `json:"feature"`
	Label     string  `json:"label"`
	Weight    float64 `json:"weight"`
	Direction string  `json:"direction,omitempty"`
}

// Model is one learned outcome model as the brain job stores it.
type Model struct {
	Name         string          `json:"name"`
	State        string          `json:"state"`
	Reason       string          `json:"reason,omitempty"`
	Version      int             `json:"version,omitempty"`
	TrainedAt    string          `json:"trainedAt,omitempty"`
	Examples     int64           `json:"examples"`
	Positives    int64           `json:"positives"`
	AUC          *float64        `json:"auc,omitempty"`
	RuleAUC      *float64        `json:"ruleAuc,omitempty"`
	GapLow       *float64        `json:"gapLow,omitempty"`
	GainAtTop    *float64        `json:"gainAtTop,omitempty"`
	Calibration  *float64        `json:"calibration,omitempty"`
	Drivers      []Driver        `json:"drivers,omitempty"`
	Scores       *Scores         `json:"scores,omitempty"`
	Decider      string          `json:"decider,omitempty"`
	RuleVersion  int             `json:"ruleVersion,omitempty"`
	RuleExamples int64           `json:"ruleExamples,omitempty"`
	Bands        []Band          `json:"bands,omitempty"`
	Recipe       json.RawMessage `json:"recipe,omitempty"`
	Trust        json.RawMessage `json:"trust,omitempty"`
}

type modelFields Model

func (m *Model) UnmarshalJSON(b []byte) error {
	var f struct {
		modelFields
		OldGainAtTop *float64 `json:"liftAtTop"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return err
	}
	*m = Model(f.modelFields)
	if m.GainAtTop == nil {
		m.GainAtTop = f.OldGainAtTop
	}
	return nil
}

// Band is one band of the rule's values with the outcome rate measured on the training split.
type Band struct {
	Label    string  `json:"label"`
	Low      float64 `json:"low"`
	High     float64 `json:"high"`
	Examples int64   `json:"examples"`
	Rate     float64 `json:"rate"`
}

// Scores sums up what a champion predicted for the family's records when it was scored.
type Scores struct {
	Table            string  `json:"table"`
	Scored           int64   `json:"scored"`
	TopCut           float64 `json:"topCut"`
	Open             int64   `json:"open"`
	Watch            int64   `json:"watch"`
	WatchChance      float64 `json:"watchChance"`
	Unreviewed       int64   `json:"unreviewed"`
	UnreviewedChance float64 `json:"unreviewedChance"`
	UnreviewedPeople int64   `json:"unreviewedPeople,omitempty"`
	PersonChance     float64 `json:"personChance,omitempty"`
	Products         int64   `json:"products,omitempty"`
	ProductTable     string  `json:"productTable,omitempty"`
}

// State is the stored state of a family's brain, written by the API when learning starts and by the job when it ends.
type State struct {
	Status    string         `json:"status"`
	Versions  map[string]int `json:"versions"`
	StartedAt time.Time      `json:"startedAt,omitzero"`
	LearnedAt string         `json:"learnedAt,omitempty"`
	RunID     string         `json:"runId,omitempty"`
	Estimate  float64        `json:"estimateUsd,omitempty"`
	Models    []Model        `json:"models,omitempty"`
	Error     string         `json:"error,omitempty"`
}

type JobStarter interface {
	StartBrain(ctx context.Context, job string, plan Plan) error
}

func Key(id string) string { return "BRAIN#" + id }

// SizeShop sizes the shop brain run from the family's rows: the minutes the examples need, twice over for the timeout.
func SizeShop(rows int64) map[string]Step {
	workers := clampWorkers(rows, 2_000_000, 10)
	minutes := int(math.Ceil(2 * (6 + float64(rows)/50000)))
	return map[string]Step{KindShop: {Workers: workers, WorkerType: WorkerG1X, Minutes: max(30, minutes)}}
}

// EstimateCost is the Glue cost of one shop learn run at its expected minutes, half its timeout.
func EstimateCost(rows int64) float64 {
	return math.Round(RunUSD(SizeShop(rows))/2*100) / 100
}

func ReadState(ctx context.Context, b home.BlobStore, id string) (State, bool, error) {
	body, ok, err := b.GetBlob(ctx, Key(id), LatestSK)
	if err != nil || !ok {
		return State{}, false, err
	}
	var s State
	if err := json.Unmarshal(body, &s); err != nil {
		return State{}, false, fmt.Errorf("decode brain of %s: %w", id, err)
	}
	return s, true, nil
}

// StartLearning starts the gated brainlearn workflow on the shop plan and stores the learning state.
func StartLearning(ctx context.Context, b home.BlobStore, r Runner, p Plan, rows int64, now time.Time) (State, error) {
	prev, _, err := ReadState(ctx, b, p.Dataset)
	if err != nil {
		return State{}, err
	}
	plan, err := json.Marshal(p)
	if err != nil {
		return State{}, fmt.Errorf("encode the plan of %s: %w", p.Dataset, err)
	}
	steps := SizeShop(rows)
	run := LearnRun{Dataset: p.Dataset, Kind: KindShop, Mode: ModeFull, Plan: plan, Rows: rows, Record: ShopRecord, Steps: steps}
	if err := r.StartLearn(ctx, run); err != nil {
		return State{}, err
	}
	next := prev
	next.Status, next.Versions, next.StartedAt, next.Estimate, next.Error = StateLearning, p.Versions(), now, EstimateCost(rows), ""
	if err := writeState(ctx, b, p.Dataset, next, now); err != nil {
		return State{}, err
	}
	return next, addToIndex(ctx, b, p.Dataset, now)
}

// RefreshLearning starts learning when the stored brain read other table versions and no run started recently.
func RefreshLearning(ctx context.Context, b home.BlobStore, r Runner, p Plan, rows int64, now time.Time) (State, error) {
	s, _, err := ReadState(ctx, b, p.Dataset)
	if err != nil {
		return State{}, err
	}
	if len(p.Supported()) == 0 || maps.Equal(s.Versions, p.Versions()) && s.Status != StateLearning {
		return s, nil
	}
	if s.Status == StateLearning && now.Sub(s.StartedAt) < RelearnAfter {
		return s, nil
	}
	return StartLearning(ctx, b, r, p, rows, now)
}

// ReadIndex lists the families that learned at least once, for the weekly run.
func ReadIndex(ctx context.Context, b home.BlobStore) ([]string, error) {
	body, ok, err := b.GetBlob(ctx, IndexPK, IndexSK)
	if err != nil || !ok {
		return nil, err
	}
	var ids []string
	if err := json.Unmarshal(body, &ids); err != nil {
		return nil, fmt.Errorf("decode the brain index: %w", err)
	}
	return ids, nil
}

func addToIndex(ctx context.Context, b home.BlobStore, id string, now time.Time) error {
	ids, err := ReadIndex(ctx, b)
	if err != nil || slices.Contains(ids, id) {
		return err
	}
	body, err := json.Marshal(append(ids, id))
	if err != nil {
		return fmt.Errorf("encode the brain index: %w", err)
	}
	return b.PutBlob(ctx, IndexPK, IndexSK, body, now)
}

func writeState(ctx context.Context, b home.BlobStore, id string, s State, now time.Time) error {
	body, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode brain of %s: %w", id, err)
	}
	return b.PutBlob(ctx, Key(id), LatestSK, body, now)
}

// DeciderOf says whether the model or the rule decides an outcome; "" when neither scored the records.
func DeciderOf(m *Model) string {
	switch {
	case m.Scores == nil:
		return ""
	case m.Decider != "":
		return m.Decider
	case m.State == "champion":
		return DeciderModel
	}
	return ""
}

// Predictions turns what decides each outcome of a stored brain, model or rule, into what the action rules read.
func Predictions(s State) map[string]home.Prediction {
	out := map[string]home.Prediction{}
	for i := range s.Models {
		m := &s.Models[i]
		decider := DeciderOf(m)
		if decider == "" {
			continue
		}
		name := fmt.Sprintf("%s@%d", m.Name, m.Version)
		if decider == DeciderRule {
			name = "rule: " + RuleOf(m.Name)
		}
		drivers := make([]home.PredictionDriver, 0, len(m.Drivers))
		for _, d := range m.Drivers {
			if decider == DeciderRule {
				break
			}
			drivers = append(drivers, home.PredictionDriver{Feature: d.Feature, Label: d.Label, Direction: d.Direction, Weight: d.Weight})
		}
		sc := m.Scores
		out[m.Name] = home.Prediction{Model: name, Decider: decider, Version: m.Version, Drivers: drivers, TopCut: sc.TopCut,
			People: sc.UnreviewedPeople, PersonChance: sc.PersonChance,
			Open: sc.Open, Watch: sc.Watch, WatchChance: sc.WatchChance, Unreviewed: sc.Unreviewed, UnreviewedChance: sc.UnreviewedChance,
			ScoreTable: sc.Table, ProductTable: sc.ProductTable}
	}
	return out
}

// RuleOf names the rule baseline of an outcome; a goal's own outcome uses the buyer's earlier orders.
func RuleOf(name string) string {
	if o, ok := outcomeLabels[name]; ok {
		return o.Rule
	}
	return GoalRule
}

package recipeevents

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/registry"
)

const (
	StateScored    = "scored"
	StateDuplicate = "duplicate"
	StateRefused   = "refused"

	ReasonOptedOut = "opted_out"
	Window         = 24 * time.Hour
	maxIDLength    = 200
	maxCached      = 16
)

var (
	ErrBadEvent = errors.New("bad event")
	ErrNotFound = errors.New("not found")
)

type Event struct {
	EventID string         `json:"eventId"`
	UnitKey string         `json:"unitKey"`
	Record  map[string]any `json:"record,omitempty"`
}

type Result struct {
	State        string  `json:"state"`
	Reason       string  `json:"reason,omitempty"`
	RunID        string  `json:"runId,omitempty"`
	ModelVersion int     `json:"modelVersion,omitempty"`
	Score        float64 `json:"score,omitempty"`
}

type Recipes interface {
	GetLive(ctx context.Context, recipeID string) (mr.Live, error)
	GetVersion(ctx context.Context, recipeID string, n int) (mr.Version, error)
}

type Seen interface {
	MarkSeen(ctx context.Context, recipeID, eventID string, now time.Time) (bool, error)
	Forget(ctx context.Context, recipeID, eventID string) error
}

type OptOuts interface {
	FindOptedOut(ctx context.Context, programID string, personKeys []string) (map[string]bool, error)
}

type Objects interface {
	Open(ctx context.Context, key string) (io.ReadCloser, error)
	PutJSON(ctx context.Context, key string, v any) error
}

type Flows interface {
	StartFlow(ctx context.Context, in mr.FlowInput) error
}

type Counter interface {
	Count(ctx context.Context, recipeID, state, reason string)
}

// Lane answers one event of a recipe: dedup, opt-out, the online score with the live champion, then the score flow
// from its filter block, so the filter, arm, arbiter, approve mode and rate limit of the batch flow apply unchanged.
type Lane struct {
	Recipes Recipes
	Seen    Seen
	OptOuts OptOuts
	Objects Objects
	Flows   Flows
	Counter Counter
	Now     func() time.Time

	mu     sync.Mutex
	models map[string]*registry.Ensemble
}

func (l *Lane) Handle(ctx context.Context, family, recipeID string, e Event) (Result, error) {
	if err := checkEvent(e); err != nil {
		return Result{}, err
	}
	live, r, err := l.readRecipe(ctx, family, recipeID)
	if err != nil {
		return Result{}, err
	}
	if reason := reactiveRefusal(r, live); reason != "" {
		return l.finish(ctx, recipeID, Result{State: StateRefused, Reason: reason}, "not_reactive"), nil
	}
	now := l.Now().UTC()
	fresh, err := l.Seen.MarkSeen(ctx, recipeID, e.EventID, now)
	if err != nil {
		return Result{}, err
	}
	if !fresh {
		return l.finish(ctx, recipeID, Result{State: StateDuplicate, Reason: "event " + e.EventID + " was seen in the last 24 hours"}, ""), nil
	}
	res, err := l.score(ctx, r, live, e, now)
	if err != nil {
		return Result{}, errors.Join(err, l.Seen.Forget(ctx, recipeID, e.EventID))
	}
	reason := ""
	if res.State == StateRefused {
		reason = ReasonOptedOut
	}
	return l.finish(ctx, recipeID, res, reason), nil
}

func checkEvent(e Event) error {
	switch {
	case strings.TrimSpace(e.EventID) == "" || len(e.EventID) > maxIDLength:
		return fmt.Errorf("%w: an event names its eventId, up to %d characters", ErrBadEvent, maxIDLength)
	case strings.TrimSpace(e.UnitKey) == "" || len(e.UnitKey) > maxIDLength:
		return fmt.Errorf("%w: an event names its unitKey, up to %d characters", ErrBadEvent, maxIDLength)
	}
	return nil
}

func (l *Lane) readRecipe(ctx context.Context, family, recipeID string) (mr.Live, mr.Recipe, error) {
	live, err := l.Recipes.GetLive(ctx, recipeID)
	if errors.Is(err, mr.ErrNotFound) {
		return live, mr.Recipe{}, fmt.Errorf("recipe %s has no live version: %w", recipeID, ErrNotFound)
	}
	if err != nil {
		return live, mr.Recipe{}, err
	}
	v, err := l.Recipes.GetVersion(ctx, recipeID, live.RecipeVersion)
	if err != nil {
		return live, mr.Recipe{}, err
	}
	r, err := v.Recipe()
	if err != nil {
		return live, r, err
	}
	if r.Family != family {
		return live, r, fmt.Errorf("recipe %s is not a recipe of %s: %w", recipeID, family, ErrNotFound)
	}
	return live, r, nil
}

func reactiveRefusal(r mr.Recipe, live mr.Live) string {
	switch {
	case !slices.Contains([]string{mr.PurposeRank, mr.PurposeClassify}, r.Purpose):
		return "only a rank or classify recipe answers events; this one is " + r.Purpose
	case !r.IsPersonUnit():
		return "only a recipe on people answers events; this one picks " + r.Unit.Kind
	case live.Champion.Version == 0:
		return "the recipe has no live model yet"
	}
	return ""
}

func (l *Lane) score(ctx context.Context, r mr.Recipe, live mr.Live, e Event, now time.Time) (Result, error) {
	out, err := l.OptOuts.FindOptedOut(ctx, mr.CompileProgram(r).Program, []string{e.UnitKey})
	if err != nil {
		return Result{}, err
	}
	if out[e.UnitKey] {
		return Result{State: StateRefused, Reason: "the person opted out; nothing was scored"}, nil
	}
	model, err := l.model(ctx, live.Champion)
	if err != nil {
		return Result{}, err
	}
	values := numbers(e.Record)
	row, _ := registry.MergeFeatures(model.Features, nil, values)
	score := model.Predict(row)
	in := mr.FlowInput{RecipeID: r.RecipeID, Flow: mr.FlowScore, RecipeVersion: live.RecipeVersion, ModelVersion: live.Champion.Version,
		RunID: RunID(r.RecipeID, e.EventID, now), RunDay: now.Format("2006-01-02"), Mode: mr.ModeRun, Trigger: mr.TriggerEvent}
	in.Resume = &mr.Resume{RunID: in.RunID, Block: mr.BlockFilter}
	if err := l.writeScores(ctx, r, in, e.UnitKey, score, values, now); err != nil {
		return Result{}, err
	}
	if err := l.Flows.StartFlow(ctx, in); err != nil {
		return Result{}, err
	}
	return Result{State: StateScored, Reason: fmt.Sprintf("scored %.4f with model %d; run %s filters and sends it", score, live.Champion.Version, in.RunID),
		RunID: in.RunID, ModelVersion: live.Champion.Version, Score: score}, nil
}

// RunID names the run of one event; the day keeps a repeat after the dedup window apart from the first.
func RunID(recipeID, eventID string, now time.Time) string {
	sum := sha256.Sum256([]byte(recipeID + "\x00" + eventID))
	return "ev-" + now.Format("20060102T150405") + "-" + hex.EncodeToString(sum[:8])
}

func numbers(record map[string]any) map[string]float64 {
	out := make(map[string]float64, len(record))
	for k, v := range record {
		switch x := v.(type) {
		case float64:
			out[k] = x
		case bool:
			out[k] = map[bool]float64{false: 0, true: 1}[x]
		case string:
			if f, err := strconv.ParseFloat(x, 64); err == nil && !math.IsNaN(f) {
				out[k] = f
			}
		}
	}
	return out
}

// TreesKey is where a recipe model's trees are: the model's own path, else the registry layout of its ref.
func TreesKey(m mr.ModelRef) string {
	if m.Path != "" {
		return strings.TrimSuffix(m.Path, "/") + "/trees.json"
	}
	return fmt.Sprintf("models/%s/%d/trees.json", m.Ref, m.Version)
}

func (l *Lane) model(ctx context.Context, m mr.ModelRef) (*registry.Ensemble, error) {
	key := TreesKey(m)
	l.mu.Lock()
	cached := l.models[key]
	l.mu.Unlock()
	if cached != nil {
		return cached, nil
	}
	body, err := l.Objects.Open(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("open the live model %d: %w", m.Version, err)
	}
	defer body.Close()
	e, err := registry.LoadEnsemble(body)
	if err != nil {
		return nil, fmt.Errorf("the live model %d cannot be scored online: %w", m.Version, err)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.models == nil || len(l.models) >= maxCached {
		l.models = map[string]*registry.Ensemble{}
	}
	l.models[key] = e
	return e, nil
}

type unit struct {
	Key    string             `json:"unitKey"`
	Score  float64            `json:"score"`
	Values map[string]float64 `json:"values,omitempty"`
	Rows   int                `json:"rows"`
}

// writeScores writes the score, store and monitor outputs of the event's run, which the run carries into its filter
// block as a resumed run does.
func (l *Lane) writeScores(ctx context.Context, r mr.Recipe, in mr.FlowInput, unitKey string, score float64, values map[string]float64, now time.Time) error {
	snapshot := fmt.Sprintf("executions/%s/%s/scores.json", in.RunID, mr.BlockScore)
	if err := l.Objects.PutJSON(ctx, snapshot, map[string]any{"units": []unit{{Key: unitKey, Score: score, Values: values, Rows: 1}}}); err != nil {
		return err
	}
	table := fmt.Sprintf("ds_%s__events_%s", r.Family, strings.ReplaceAll(r.RecipeID, "-", "_"))
	at := now.Format(time.RFC3339)
	outputs := []struct {
		block, sentence string
		data            map[string]any
	}{
		{mr.BlockScore, "Scored one event with the live model.", map[string]any{"scores": map[string]any{"table": table, "snapshot": snapshot}, "rows": 1, "units": 1, "scoredAt": at}},
		{mr.BlockStore, "Stored the event's score.", map[string]any{"scoreTable": table, "snapshot": snapshot, "rows": 1, "units": 1}},
		{mr.BlockMonitor, "One event is not watched for drift.", map[string]any{"flag": false}},
	}
	for _, o := range outputs {
		c, _ := mr.ContractOf(o.block)
		env := runner.Envelope{Contract: c.Contract, RecipeID: r.RecipeID, RecipeVersion: in.RecipeVersion, ModelVersion: in.ModelVersion, Block: o.block,
			BlockVersion: 1, Source: mr.SourceDefault, RunID: in.RunID, StartedAt: at, EndedAt: at, State: mr.RunPassed,
			Counts: runner.Counts{In: 1, Out: 1}, Carry: map[string]string{}, Sentence: o.sentence, Data: o.data}
		if err := l.Objects.PutJSON(ctx, runner.OutputKey(in.RunID, o.block), env); err != nil {
			return err
		}
	}
	return nil
}

func (l *Lane) finish(ctx context.Context, recipeID string, res Result, reason string) Result {
	if l.Counter != nil {
		l.Counter.Count(ctx, recipeID, res.State, reason)
	}
	slog.InfoContext(ctx, "RecipeEvent", "recipe", recipeID, "state", res.State, "reason", res.Reason, "run", res.RunID)
	return res
}

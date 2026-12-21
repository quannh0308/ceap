package recipeevents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const recipeBody = `{"schema":1,"recipeId":"buyers","title":"Buyers who order again","family":"shop","table":"shop","purpose":"classify",
"unit":{"kind":"customer","key":["customer_id"]},"blocks":{"data":{"source":"default","version":1,"settings":{"plan":{"dataset":"shop",
"orders":{"dataset":"shop","key":"invoice","ordered":"invoice_date","person":"customer_id","version":1},"outcomes":null}}},
"select":{"source":"default","version":1,"settings":{"n":20,"rule":"top_n"}},"send":{"source":"default","version":1,"settings":{"kind":"list_only"}},
"target":{"source":"default","version":1,"settings":{"horizonDays":90,"label":"repurchase"}}},"arms":{"kind":"salted","holdout":0.2},"approve":"accepted_version"}`

type fakeRecipes struct {
	live mr.Live
	body string
}

func (f *fakeRecipes) GetLive(context.Context, string) (mr.Live, error) { return f.live, nil }
func (f *fakeRecipes) GetVersion(_ context.Context, _ string, n int) (mr.Version, error) {
	return mr.Version{Version: n, Body: f.body}, nil
}

type memSeen struct{ at map[string]time.Time }

func (m *memSeen) MarkSeen(_ context.Context, recipeID, eventID string, now time.Time) (bool, error) {
	k := SeenPK(recipeID, eventID)
	if t, ok := m.at[k]; ok && now.Before(t.Add(Window)) {
		return false, nil
	}
	m.at[k] = now
	return true, nil
}

func (m *memSeen) Forget(_ context.Context, recipeID, eventID string) error {
	delete(m.at, SeenPK(recipeID, eventID))
	return nil
}

type memOptOuts map[string]bool

func (m memOptOuts) FindOptedOut(_ context.Context, _ string, keys []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, k := range keys {
		out[k] = m[k]
	}
	return out, nil
}

type memObjects struct {
	files  map[string][]byte
	opened []string
}

func (m *memObjects) Open(_ context.Context, key string) (io.ReadCloser, error) {
	m.opened = append(m.opened, key)
	b, ok := m.files[key]
	if !ok {
		return nil, errors.New("no such key " + key)
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (m *memObjects) PutJSON(_ context.Context, key string, v any) error {
	b, err := json.Marshal(v)
	m.files[key] = b
	return err
}

type memFlows struct {
	started []mr.FlowInput
	fail    error
}

func (m *memFlows) StartFlow(_ context.Context, in mr.FlowInput) error {
	if m.fail != nil {
		return m.fail
	}
	m.started = append(m.started, in)
	return nil
}

type memCounter map[string]int

func (m memCounter) Count(_ context.Context, _, state, reason string) { m[state+"/"+reason]++ }

// trees is a one-leaf model whose score is sigmoid(leaf): the leaf tells the two models apart.
func trees(leaf float64) []byte {
	return fmt.Appendf(nil, `{"learner":{"feature_names":["orders"],"learner_model_param":{"base_score":"0.5"},
"gradient_booster":{"model":{"trees":[{"left_children":[-1],"right_children":[-1],"split_indices":[0],"split_conditions":[%g],"default_left":[0]}]}}}}`, leaf)
}

type rig struct {
	lane    *Lane
	recipes *fakeRecipes
	objects *memObjects
	flows   *memFlows
	counter memCounter
	clock   time.Time
}

func newRig() *rig {
	g := &rig{recipes: &fakeRecipes{body: recipeBody, live: mr.Live{RecipeVersion: 1, Champion: mr.ModelRef{Version: 2, Ref: "buyers", Path: "models/buyers/2/"}}},
		objects: &memObjects{files: map[string][]byte{"models/buyers/1/trees.json": trees(-1), "models/buyers/2/trees.json": trees(1)}},
		flows:   &memFlows{}, counter: memCounter{}, clock: time.Date(2026, 12, 21, 21, 0, 0, 0, time.UTC)}
	g.lane = &Lane{Recipes: g.recipes, Seen: &memSeen{at: map[string]time.Time{}}, OptOuts: memOptOuts{"opted-out": true}, Objects: g.objects,
		Flows: g.flows, Counter: g.counter, Now: func() time.Time { return g.clock }}
	return g
}

func (g *rig) send(t *testing.T, id, unit string) Result {
	t.Helper()
	res, err := g.lane.Handle(context.Background(), "shop", "buyers", Event{EventID: id, UnitKey: unit, Record: map[string]any{"orders": 3.0}})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestTheSameEventSentTwiceIsScoredOnce(t *testing.T) {
	g := newRig()
	first, second := g.send(t, "e-1", "c-7"), g.send(t, "e-1", "c-7")
	if first.State != StateScored || second.State != StateDuplicate {
		t.Fatalf("%+v %+v", first, second)
	}
	if len(g.flows.started) != 1 || g.counter["duplicate/"] != 1 || g.counter["scored/"] != 1 {
		t.Fatalf("flows %d counts %v", len(g.flows.started), g.counter)
	}
	g.clock = g.clock.Add(Window)
	if again := g.send(t, "e-1", "c-7"); again.State != StateScored || again.RunID == first.RunID {
		t.Fatalf("after the window: %+v", again)
	}
}

func TestAnOptedOutPersonIsRefusedBeforeScoringAndCounted(t *testing.T) {
	g := newRig()
	res := g.send(t, "e-2", "opted-out")
	if res.State != StateRefused || !strings.Contains(res.Reason, "opted out") {
		t.Fatalf("%+v", res)
	}
	if len(g.objects.opened) != 0 || len(g.flows.started) != 0 || g.counter["refused/"+ReasonOptedOut] != 1 {
		t.Fatalf("opened %v flows %d counts %v", g.objects.opened, len(g.flows.started), g.counter)
	}
}

func TestARollbackChangesTheModelTheNextEventUses(t *testing.T) {
	g := newRig()
	before := g.send(t, "e-3", "c-1")
	g.recipes.live.Champion = mr.ModelRef{Version: 1, Ref: "buyers", Path: "models/buyers/1/"}
	after := g.send(t, "e-4", "c-1")
	if before.ModelVersion != 2 || after.ModelVersion != 1 || before.Score <= after.Score {
		t.Fatalf("%+v %+v", before, after)
	}
	if g.flows.started[1].ModelVersion != 1 || g.flows.started[1].Trigger != mr.TriggerEvent {
		t.Fatalf("%+v", g.flows.started[1])
	}
}

func TestTheRunStartsAtFilterWithTheEventsScoreCarried(t *testing.T) {
	g := newRig()
	res := g.send(t, "e-5", "c-9")
	in := g.flows.started[0]
	if in.Resume == nil || in.Resume.Block != mr.BlockFilter || in.Resume.RunID != in.RunID || in.Mode != mr.ModeRun {
		t.Fatalf("%+v", in)
	}
	var store runner.Envelope
	if err := json.Unmarshal(g.objects.files[runner.OutputKey(res.RunID, mr.BlockStore)], &store); err != nil {
		t.Fatal(err)
	}
	if err := mr.ValidateOutput(mr.BlockStore, g.objects.files[runner.OutputKey(res.RunID, mr.BlockStore)]); err != nil {
		t.Fatal(err)
	}
	var snap struct {
		Units []unit `json:"units"`
	}
	if err := json.Unmarshal(g.objects.files[store.Data["snapshot"].(string)], &snap); err != nil {
		t.Fatal(err)
	}
	if len(snap.Units) != 1 || snap.Units[0].Key != "c-9" || snap.Units[0].Score != res.Score || snap.Units[0].Values["orders"] != 3 {
		t.Fatalf("%+v", snap)
	}
	for _, b := range []string{mr.BlockScore, mr.BlockMonitor} {
		if err := mr.ValidateOutput(b, g.objects.files[runner.OutputKey(res.RunID, b)]); err != nil {
			t.Errorf("%s: %v", b, err)
		}
	}
}

func TestAFailedStartForgetsTheEventSoARetryScoresIt(t *testing.T) {
	g := newRig()
	g.flows.fail = errors.New("throttled")
	if _, err := g.lane.Handle(context.Background(), "shop", "buyers", Event{EventID: "e-6", UnitKey: "c-1"}); err == nil {
		t.Fatal("want the start error")
	}
	g.flows.fail = nil
	if res := g.send(t, "e-6", "c-1"); res.State != StateScored {
		t.Fatalf("%+v", res)
	}
}

func TestOnlyARankOrClassifyRecipeOnPeopleWithALiveModelAnswers(t *testing.T) {
	cases := map[string]func(g *rig){
		"forecast": func(g *rig) { g.recipes.body = strings.Replace(recipeBody, `"classify"`, `"forecast"`, 1) },
		"no model": func(g *rig) { g.recipes.live.Champion = mr.ModelRef{} },
	}
	for name, change := range cases {
		g := newRig()
		change(g)
		res, err := g.lane.Handle(context.Background(), "shop", "buyers", Event{EventID: "e", UnitKey: "c"})
		if err != nil || res.State != StateRefused || len(g.flows.started) != 0 {
			t.Errorf("%s: %+v %v", name, res, err)
		}
	}
	g := newRig()
	if _, err := g.lane.Handle(context.Background(), "other", "buyers", Event{EventID: "e", UnitKey: "c"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("another family: %v", err)
	}
	if _, err := g.lane.Handle(context.Background(), "shop", "buyers", Event{UnitKey: "c"}); !errors.Is(err, ErrBadEvent) {
		t.Errorf("no event id: %v", err)
	}
}

func TestRecordValuesAreReadAsNumbers(t *testing.T) {
	got := numbers(map[string]any{"a": 2.5, "b": true, "c": "4", "d": "x", "e": nil})
	if len(got) != 3 || got["a"] != 2.5 || got["b"] != 1 || got["c"] != 4 {
		t.Fatalf("%v", got)
	}
}

package recipeevents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/recipefeatures"
)

type modelRecipes struct {
	*fakeRecipes
	models map[int]mr.Model
}

func (m modelRecipes) GetModel(_ context.Context, _ string, n int) (mr.Model, error) {
	got, ok := m.models[n]
	if !ok {
		return mr.Model{}, mr.ErrNotFound
	}
	return got, nil
}

type fakeServer struct {
	got  recipefeatures.Scored
	err  error
	seen []recipefeatures.Version
}

func (f *fakeServer) Serve(_ context.Context, v recipefeatures.Version, _ string, _ map[string]any, _ time.Time) (recipefeatures.Scored, error) {
	f.seen = append(f.seen, v)
	return f.got, f.err
}

func sageMakerRig(server *fakeServer) *rig {
	g := newRig()
	models := map[int]mr.Model{2: {Version: 2, Made: mr.Made{Backend: mr.BackendSageMaker, Learner: mr.LearnerXGBoost}}, 1: {Version: 1, Made: mr.Made{Backend: mr.BackendGlue}}}
	g.lane.Recipes = modelRecipes{fakeRecipes: g.recipes, models: models}
	g.lane.SageMaker = server
	g.lane.smOnce.Do(func() {})
	return g
}

func TestASageMakerVersionScoresThroughRecipefeaturesAndPicksItsChance(t *testing.T) {
	server := &fakeServer{got: recipefeatures.Scored{Score: 0.8, Chance: 0.35, Words: "model version 2 scored the event from 3 features from the record"}}
	g := sageMakerRig(server)
	res := g.send(t, "e-1", "c-1")
	if res.State != StateScored || res.Score != 0.8 || res.Chance != 0.35 || len(server.seen) != 1 || server.seen[0].Number != 2 {
		t.Fatalf("%+v %+v", res, server.seen)
	}
	var snap struct {
		Units []unit `json:"units"`
	}
	if err := json.Unmarshal(g.objects.files["executions/"+res.RunID+"/score/scores.json"], &snap); err != nil || snap.Units[0].Score != 0.35 {
		t.Fatalf("the run picks from the chance, as batch does: %+v %v", snap, err)
	}
	if len(g.objects.opened) != 0 {
		t.Fatalf("today's trees were opened for a SageMaker version: %v", g.objects.opened)
	}
}

func TestAGlueVersionKeepsTodaysEventScore(t *testing.T) {
	server := &fakeServer{}
	g := sageMakerRig(server)
	g.recipes.live.Champion = mr.ModelRef{Version: 1, Ref: "buyers", Path: "models/buyers/1/"}
	plain := newRig()
	plain.recipes.live.Champion = g.recipes.live.Champion
	got, want := g.send(t, "e-1", "c-1"), plain.send(t, "e-1", "c-1")
	if got.Score != want.Score || got.Chance != 0 || len(server.seen) != 0 {
		t.Fatalf("a Glue tree version must score as today: %+v vs %+v, served %v", got, want, server.seen)
	}
}

func TestAVersionMismatchIsRefusedInWordsAndTheEventCanComeAgain(t *testing.T) {
	server := &fakeServer{err: fmt.Errorf("%w: the endpoint ceap-dev-buyers still serves model version 1, but the live model is version 2", recipefeatures.ErrMismatch)}
	g := sageMakerRig(server)
	res := g.send(t, "e-9", "c-1")
	if res.State != StateRefused || !strings.Contains(res.Reason, "still serves model version 1") || len(g.flows.started) != 0 {
		t.Fatalf("%+v", res)
	}
	if g.counter["refused/"+ReasonNotServed] != 1 {
		t.Fatalf("counts %v", g.counter)
	}
	server.err, server.got = nil, recipefeatures.Scored{Score: 0.6, Chance: 0.5}
	if again := g.send(t, "e-9", "c-1"); again.State != StateScored {
		t.Fatalf("a refused event is not marked seen, so it can be sent again: %+v", again)
	}
}

func TestACheckEventScoresAndStoresNothing(t *testing.T) {
	server := &fakeServer{got: recipefeatures.Scored{Score: 0.8, Chance: 0.35}}
	g := sageMakerRig(server)
	res, err := g.lane.Handle(context.Background(), "shop", "buyers", Event{EventID: "chk-1", UnitKey: "c-1", Record: map[string]any{}, Check: true})
	if err != nil || res.State != StateChecked || res.Chance != 0.35 || res.ModelVersion != 2 {
		t.Fatalf("%+v %v", res, err)
	}
	if len(g.flows.started) != 0 || len(g.objects.files) != 2 {
		t.Fatalf("a check event started %d flows and wrote %d files", len(g.flows.started), len(g.objects.files))
	}
	if again := g.send(t, "chk-1", "c-1"); again.State != StateScored {
		t.Fatalf("a check does not mark the event seen: %+v", again)
	}
}

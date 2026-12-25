package main

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/endpoints"
)

type fakeSyncer struct {
	synced, cleared []string
	left            []string
	failSync        string
	swept           int
	sweepErr        error
}

func (f *fakeSyncer) Sync(_ context.Context, id string) (endpoints.Report, error) {
	f.synced = append(f.synced, id)
	if id == f.failSync {
		return endpoints.Report{}, errors.New("throttled")
	}
	if id == "quiet" {
		return endpoints.Report{RecipeID: id, Action: endpoints.ActionNone}, nil
	}
	return endpoints.Report{RecipeID: id, Action: endpoints.ActionServing}, nil
}

func (f *fakeSyncer) Clear(_ context.Context, id string) (endpoints.Report, error) {
	f.cleared = append(f.cleared, id)
	return endpoints.Report{RecipeID: id, Action: endpoints.ActionCleaned}, nil
}

func (f *fakeSyncer) Leftovers(context.Context) ([]string, error) { return f.left, nil }
func (f *fakeSyncer) SweepScaling(context.Context) (int, error)   { return f.swept, f.sweepErr }

type liveList []string

func (l liveList) LiveRecipes(context.Context) ([]string, error) { return l, nil }

func tagged(ids ...string) endpointRecipes {
	return func(context.Context) ([]string, error) { return ids, nil }
}

func TestAMoveSyncsOnlyItsRecipe(t *testing.T) {
	s := &fakeSyncer{left: []string{"gone"}}
	reps, err := handle(context.Background(), s, liveList{"a"}, tagged("b"), Request{RecipeID: "r1", Move: "m1"})
	if err != nil || len(reps) != 1 || reps[0].RecipeID != "r1" || !slices.Equal(s.synced, []string{"r1"}) || s.cleared != nil {
		t.Fatalf("reps %+v synced %v cleared %v err %v", reps, s.synced, s.cleared, err)
	}
}

func TestTheCheckClearsEveryRecipeThatLeftResourcesBehind(t *testing.T) {
	s := &fakeSyncer{left: []string{"a", "retired", "zz"}, swept: 2}
	reps, err := handle(context.Background(), s, liveList{"b", "a", "quiet"}, tagged("a", "c"), Request{Check: "all"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.synced, []string{"a", "b", "c", "quiet"}) {
		t.Fatalf("synced %v: each recipe with a live model or an endpoint once, in order", s.synced)
	}
	if !slices.Equal(s.cleared, []string{"retired", "zz"}) {
		t.Fatalf("cleared %v: only the recipes in no other list", s.cleared)
	}
	if len(reps) != 5 {
		t.Fatalf("reports %+v: a sync that did nothing is left out", reps)
	}
}

func TestOneFailedSyncDoesNotStopTheRest(t *testing.T) {
	s := &fakeSyncer{left: []string{"retired"}, failSync: "a", sweepErr: errors.New("scaling down")}
	reps, err := handle(context.Background(), s, liveList{"a", "b"}, tagged(), Request{Check: "all"})
	if err == nil || len(reps) != 2 || !slices.Equal(s.cleared, []string{"retired"}) {
		t.Fatalf("reps %+v cleared %v err %v", reps, s.cleared, err)
	}
	if !errors.Is(err, s.sweepErr) {
		t.Fatalf("the sweep's error must be returned too, got %v", err)
	}
}

func TestARequestWithNeitherIsRefused(t *testing.T) {
	if _, err := handle(context.Background(), &fakeSyncer{}, liveList{}, tagged(), Request{}); err == nil {
		t.Fatal("want an error")
	}
}

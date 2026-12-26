package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/endpoints"
)

type fakeSyncer struct {
	synced, cleared []string
	left            []string
	leftErr         error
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

func (f *fakeSyncer) Clear(_ context.Context, id string, tagged []endpoints.Tagged) (endpoints.Report, error) {
	if len(tagged) != 1 || tagged[0].Name != "ceap-dev-"+id+"-model" {
		return endpoints.Report{}, errors.New("cleared without its tagged resources")
	}
	f.cleared = append(f.cleared, id)
	return endpoints.Report{RecipeID: id, Action: endpoints.ActionCleaned}, nil
}

func (f *fakeSyncer) Leftovers(context.Context) (map[string][]endpoints.Tagged, error) {
	out := map[string][]endpoints.Tagged{}
	for _, id := range f.left {
		out[id] = []endpoints.Tagged{{Kind: endpoints.KindModel, Name: "ceap-dev-" + id + "-model"}}
	}
	return out, f.leftErr
}
func (f *fakeSyncer) SweepScaling(context.Context) (int, error) { return f.swept, f.sweepErr }

type liveList []string

func (l liveList) LiveRecipes(context.Context) ([]string, error)      { return l, nil }
func (l liveList) RepairReadCopies(context.Context) ([]string, error) { return nil, nil }

// brokenState fails to list live recipes and records that the repair still ran.
type brokenState struct{ repaired *bool }

func (brokenState) LiveRecipes(context.Context) ([]string, error) {
	return nil, errors.New("scan throttled")
}
func (b brokenState) RepairReadCopies(context.Context) ([]string, error) {
	*b.repaired = true
	return []string{"wrote the champion copy of r at version 2 (it read no copy)"}, nil
}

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

func TestAFailedListStopsNoOtherStep(t *testing.T) {
	listErr := errors.New("ListTags throttled")
	s := &fakeSyncer{left: []string{"retired"}, leftErr: listErr}
	repaired := false
	reps, err := handle(context.Background(), s, brokenState{&repaired}, tagged("a"), Request{Check: "all"})
	if !errors.Is(err, listErr) || !strings.Contains(err.Error(), "scan throttled") {
		t.Fatalf("both failures are returned, got %v", err)
	}
	if !slices.Equal(s.synced, []string{"a"}) || !slices.Equal(s.cleared, []string{"retired"}) || !repaired || len(reps) != 2 {
		t.Fatalf("synced %v cleared %v repaired %v reps %+v: every other step still runs", s.synced, s.cleared, repaired, reps)
	}
}

// liveState lists live recipes and records whether the read-copy repair ran.
type liveState struct {
	ids      []string
	repaired *bool
}

func (l liveState) LiveRecipes(context.Context) ([]string, error) { return l.ids, nil }
func (l liveState) RepairReadCopies(context.Context) ([]string, error) {
	*l.repaired = true
	return nil, nil
}

func TestAFailedTaggedEndpointListStopsNoOtherStep(t *testing.T) {
	tagErr := errors.New("ListEndpoints throttled")
	s := &fakeSyncer{left: []string{"retired"}, swept: 1}
	repaired := false
	failing := func(context.Context) ([]string, error) { return nil, tagErr }
	reps, err := handle(context.Background(), s, liveState{ids: []string{"a"}, repaired: &repaired}, failing, Request{Check: "all"})
	if !errors.Is(err, tagErr) {
		t.Fatalf("the failed list is returned, got %v", err)
	}
	if !slices.Equal(s.synced, []string{"a"}) || !slices.Equal(s.cleared, []string{"retired"}) || !repaired || len(reps) != 2 {
		t.Fatalf("synced %v cleared %v repaired %v reps %+v: every other step still runs", s.synced, s.cleared, repaired, reps)
	}
}

func TestAFailedScalingSweepStillRepairsReadCopies(t *testing.T) {
	sweepErr := errors.New("DescribeScalableTargets throttled")
	s := &fakeSyncer{sweepErr: sweepErr}
	repaired := false
	_, err := handle(context.Background(), s, liveState{ids: []string{"a"}, repaired: &repaired}, tagged(), Request{Check: "all"})
	if !errors.Is(err, sweepErr) || !repaired {
		t.Fatalf("err %v repaired %v: the repair runs after a failed sweep", err, repaired)
	}
}

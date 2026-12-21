package modelrecipe_test

import (
	"context"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func TestRecalibrateMovesToACopyOfTheChampionAndRollsBack(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	r := mr.Recipe{Schema: 1, RecipeID: "r-one", Family: "f", Table: "t", Purpose: mr.PurposeClassify}
	if _, err := s.Recalibrate(ctx, r.RecipeID, "rule", "x"); err == nil {
		t.Fatal("no live recipe must refuse")
	}
	if err := s.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := s.PutModel(ctx, r.RecipeID, mr.Model{Version: 1, RecipeVersion: 1, Ref: "r-one", Path: "models/r-one/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(ctx, mr.MoveRequest{RecipeID: r.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if n, _ := s.NextModel(ctx, r.RecipeID); n != 2 {
		t.Fatalf("next model %d", n)
	}
	rec, err := s.Recalibrate(ctx, r.RecipeID, "rule", "a new calibration map")
	if err != nil || rec.Kind != mr.MoveAutoPromote || rec.To.ModelVersion != 2 {
		t.Fatalf("%+v %v", rec, err)
	}
	m, _ := s.GetModel(ctx, r.RecipeID, 2)
	if m.Path != "models/r-one/1/" || !m.Passed {
		t.Fatalf("the copy keeps the champion's files: %+v", m)
	}
	if _, err := s.Move(ctx, mr.MoveRequest{RecipeID: r.RecipeID, Kind: mr.MoveRollback, To: *rec.From, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if live, _ := s.GetLive(ctx, r.RecipeID); live.Champion.Version != 1 {
		t.Fatalf("rollback %+v", live)
	}
	if mr.ModelPath("r-one", 3) != "models/r-one/3/" {
		t.Fatal("model path")
	}
}

func TestLatestDataReadsTheNewestVersion(t *testing.T) {
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	if _, err := s.LatestData(context.Background(), "none"); err == nil {
		t.Fatal("no data must be not found")
	}
}

func TestExperimentCapsAndTheRunningCost(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	caps, err := s.ExperimentCaps(ctx, "nobody")
	if err != nil || caps.USD != mr.ExperimentUSD || caps.Trials != mr.ExperimentTrials {
		t.Fatalf("defaults %+v %v", caps, err)
	}
	if _, err := s.AddExperimentCost(ctx, "x1", 0.1); err == nil {
		t.Fatal("no open experiment must refuse a cost")
	}
	c, err := s.OpenExperiment(ctx, "x1", 2)
	if err != nil || c.CapUSD != 2 || c.CostUSD != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = s.AddExperimentCost(ctx, "x1", 0.25); err != nil || c.CostUSD != 0.25 {
		t.Fatalf("%+v %v", c, err)
	}
	if c, err = s.OpenExperiment(ctx, "x1", 9); err != nil || c.CapUSD != 2 || c.CostUSD != 0.25 {
		t.Fatalf("a reopened experiment keeps its cap and total: %+v %v", c, err)
	}
}

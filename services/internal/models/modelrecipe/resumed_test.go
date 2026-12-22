package modelrecipe_test

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func TestARunResumedAfterAcceptReadsTheResultsAndWorkOfTheRunItResumed(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	now := time.Date(2026, 12, 22, 3, 14, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	first := mr.FlowInput{RecipeID: "r", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: "t1", Mode: mr.ModePractice, Trigger: mr.TriggerManual}
	if _, err := s.StartRun(ctx, first, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	train := mr.BlockState{State: mr.RunPassed, CostUSD: 0.1037, In: 906048, Out: 5, Sentence: "Trained 4 band models."}
	if err := s.SetBlock(ctx, first, mr.BlockTrain, train); err != nil {
		t.Fatal(err)
	}
	now = now.Add(13 * time.Minute)
	if _, err := s.ParkRun(ctx, first, mr.BlockAccept); err != nil {
		t.Fatal(err)
	}
	now = now.Add(37 * time.Minute)
	next, err := s.ResumeInput(ctx, "r", mr.FlowTrain, "t1", "t2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartRun(ctx, next, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBlock(ctx, next, mr.BlockTrain, mr.BlockState{State: "carried", OutputKey: "executions/t1/train/output.json"}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	if err := s.FinishRun(ctx, next, mr.RunPassed, ""); err != nil {
		t.Fatal(err)
	}
	runs, err := s.Runs(ctx, "r", 1)
	if err != nil || len(runs) != 1 || runs[0].RunID != "t2" {
		t.Fatalf("%+v %v", runs, err)
	}
	got := runs[0].Blocks[mr.BlockTrain]
	if got.State != "carried" || got.Sentence != train.Sentence || got.CostUSD != train.CostUSD || got.Out != 5 || got.OutputKey != "executions/t1/train/output.json" {
		t.Fatalf("carried train %+v", got)
	}
	if w := runs[0].Worked(); w != 13*time.Minute+time.Second {
		t.Fatalf("worked %s, want the 13 min before the wait and 1 s after it", w)
	}
}

package modelrecipe_test

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

var trainRecord = mr.BlockState{State: mr.RunPassed, CostUSD: 0.1037, In: 906048, Out: 5, Sentence: "Trained 4 band models."}

func TestARunResumedAfterAcceptReadsTheResultsAndWorkOfTheRunItResumed(t *testing.T) {
	s := resumedAfterAccept(t)
	runs, err := s.Runs(context.Background(), "r", 1)
	if err != nil || len(runs) != 1 || runs[0].RunID != "t2" {
		t.Fatalf("%+v %v", runs, err)
	}
	got := runs[0].Blocks[mr.BlockTrain]
	if got.State != "carried" || got.Sentence != trainRecord.Sentence || got.CostUSD != trainRecord.CostUSD || got.Out != 5 || got.OutputKey != "executions/t1/train/output.json" {
		t.Fatalf("carried train %+v", got)
	}
	if w := runs[0].Worked(); w != 13*time.Minute+time.Second {
		t.Fatalf("worked %s, want the 13 min before the wait and 1 s after it", w)
	}
}

// resumedAfterAccept is a train run that worked 13 minutes, parked for Accept, waited 37 minutes, and was resumed as a
// run that carried its train block and finished in a second.
func resumedAfterAccept(t *testing.T) *mr.Store {
	t.Helper()
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	now := time.Date(2026, 12, 22, 3, 14, 0, 0, time.UTC)
	s.Now = func() time.Time { return now }
	first := mr.FlowInput{RecipeID: "r", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: "t1", Mode: mr.ModePractice, Trigger: mr.TriggerManual}
	if _, err := s.StartRun(ctx, first, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetBlock(ctx, first, mr.BlockTrain, trainRecord); err != nil {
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
	return s
}

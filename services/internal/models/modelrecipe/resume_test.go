package modelrecipe_test

import (
	"context"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func TestTheFirstTrainRunOfANewRecipeResumesAtAccept(t *testing.T) {
	ctx := context.Background()
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	in := mr.FlowInput{RecipeID: "r-new", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: "t1", Mode: mr.ModeRun, Trigger: mr.TriggerManual}
	if _, err := s.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ParkRun(ctx, in, mr.BlockAccept); err != nil {
		t.Fatal(err)
	}
	if err := s.ApproveRun(ctx, "r-new", mr.FlowTrain, "t1", "owner"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ResumeInput(ctx, "r-new", mr.FlowTrain, "t1", "t2")
	if err != nil || got.Resume == nil || got.Resume.Block != mr.BlockAccept || got.RunID != "t2" {
		t.Fatalf("%+v %v", got, err)
	}
}

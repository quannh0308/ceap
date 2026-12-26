package modelrecipe_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

func TestAnExpiredAndAResumedRunReadCEAPsOwnSentenceNotAnUnexpectedError(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	s := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	s.Now = func() time.Time { return now }
	for _, run := range []string{"t-expired", "t-resumed"} {
		in := mr.FlowInput{RecipeID: "r-new", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: run, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
		if _, err := s.StartRun(ctx, in, mr.Pointer{}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ParkRun(ctx, in, mr.BlockAccept); err != nil {
			t.Fatal(err)
		}
		if err := s.ApproveRun(ctx, "r-new", mr.FlowTrain, run, "owner"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.ResumeInput(ctx, "r-new", mr.FlowTrain, "t-resumed", "t-next"); err != nil {
		t.Fatal(err)
	}
	now = now.Add((mr.WaitDays + 1) * 24 * time.Hour)
	if _, err := s.ResumeInput(ctx, "r-new", mr.FlowTrain, "t-expired", "t-late"); !errors.Is(err, mr.ErrExpired) {
		t.Fatalf("a run past its wait must expire: %v", err)
	}
	for run, want := range map[string]string{"t-expired": "No one approved this run in 7 days, so it expired.", "t-resumed": "Resumed as t-next"} {
		got, err := s.GetRun(ctx, "r-new", mr.FlowTrain, run)
		if words := plain.Failure(got.Error); err != nil || !strings.HasPrefix(words, want) || strings.Contains(words, "did not expect") {
			t.Errorf("%s stored %q, which reads %q; want %q", run, got.Error, words, want)
		}
		if !strings.HasPrefix(got.Error, "permanent: ") {
			t.Errorf("%s stored %q without CEAP's own mark", run, got.Error)
		}
	}
}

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

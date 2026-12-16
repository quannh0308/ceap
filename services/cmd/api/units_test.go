package main

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

type gotRun struct{ in gap.RunInput }

func (g *gotRun) StartRun(_ context.Context, in gap.RunInput) error {
	g.in = in
	return nil
}

type gotTraining struct{ target registry.Target }

func (g *gotTraining) StartTraining(_ context.Context, _ string, t registry.Target) (string, error) {
	g.target = t
	return "arn:exec", nil
}

type failingOwners struct{}

var errNoOwners = errors.New("boom")

func (failingOwners) GetOwner(context.Context, string, string) (org.Owner, bool, error) {
	return org.Owner{}, false, errNoOwners
}

func TestRunsAndTrainingsCarryTheProgramsUnit(t *testing.T) {
	m := orgtest.Example()
	m.Owners["program|fraud-check"] = org.Owner{Kind: "program", ID: "fraud-check", Unit: "u_fraud"}
	runs := &gotRun{}
	if err := (unitRuns{Starter: runs, owners: m}).StartRun(context.Background(), gap.RunInput{ProgramID: "fraud-check"}); err != nil || runs.in.Unit != "u_fraud" {
		t.Fatalf("run input %+v, err %v", runs.in, err)
	}
	trainings := &gotTraining{}
	if _, err := (unitTrainer{WorkflowStarter: trainings, owners: m}).StartTraining(context.Background(), "m", registry.Target{Program: "review-request"}); err != nil || trainings.target.Unit != org.RootUnit {
		t.Fatalf("training %+v, err %v", trainings.target, err)
	}
	if err := (unitRuns{Starter: runs, owners: failingOwners{}}).StartRun(context.Background(), gap.RunInput{ProgramID: "x"}); !errors.Is(err, errNoOwners) {
		t.Fatalf("err = %v", err)
	}
	if _, err := (unitTrainer{WorkflowStarter: trainings, owners: failingOwners{}}).StartTraining(context.Background(), "m", registry.Target{Program: "x"}); !errors.Is(err, errNoOwners) {
		t.Fatalf("err = %v", err)
	}
}

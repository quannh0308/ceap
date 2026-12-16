package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// unitRuns starts a program run with the unit that owns the program in its input.
type unitRuns struct {
	gap.Starter
	owners org.OwnerReader
}

func (u unitRuns) StartRun(ctx context.Context, in gap.RunInput) error {
	unit, err := org.UnitOf(ctx, u.owners, "program", in.ProgramID)
	if err != nil {
		return err
	}
	in.Unit = unit
	return u.Starter.StartRun(ctx, in)
}

// unitTrainer starts a training with the unit that owns the model's program in its input.
type unitTrainer struct {
	registry.WorkflowStarter
	owners org.OwnerReader
}

func (u unitTrainer) StartTraining(ctx context.Context, name string, target registry.Target) (string, error) {
	unit, err := org.UnitOf(ctx, u.owners, "program", target.Program)
	if err != nil {
		return "", err
	}
	target.Unit = unit
	return u.WorkflowStarter.StartTraining(ctx, name, target)
}

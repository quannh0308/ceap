package main

import (
	"context"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// scoreSageMaker reads the batch scores the serve job wrote for a SageMaker-trained version: trees scored in the
// job, a network on CPU Batch Transform. With the latest-order pick each buyer gets their latest order's chance, as a
// Glue version's scores are read.
func scoreSageMaker(ctx context.Context, b *runner.BlockInput, m mr.Model) (scored, error) {
	_, plan, err := outcomeTable(b.Recipe)
	if err != nil {
		return scored{}, err
	}
	table := ServeTable(b.Recipe.Family, b.Recipe.RecipeID)
	s, _ := mr.Settings[mr.ScoreSettings](b.Recipe.Block(mr.BlockScore))
	q := outcomeSQL(table, b.Flow.ModelVersion)
	if s.Pick == mr.PickLatestOrder && plan != nil && plan.Orders != nil && plan.Orders.Person != "" {
		q = latestOrderSQL(table, b.Flow.ModelVersion, plan.Orders, asOf(b.Flow))
	}
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return scored{}, fmt.Errorf("read the serve scores of model version %d: %w", b.Flow.ModelVersion, err)
	}
	if len(rows) == 0 {
		return scored{}, permanent("the serve job wrote no scores of SageMaker model version %d in %s; run the score again", b.Flow.ModelVersion, table)
	}
	out := outcomeUnits(rows, b, table)
	out.words = fmt.Sprintf("Read the scores of %d %s that SageMaker model version %d wrote in the serve job.", len(out.units),
		mr.UnitPlural(b.Recipe.Unit.Kind), m.Version)
	return out, nil
}

// runTransform answers a Map task that asks for a Batch Transform: a SageMaker version's batch scoring runs inside
// the score block's serve job, which starts, waits for and reads its own CPU transform.
func runTransform(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, permanent("a Batch Transform runs inside the score block's serve job; no Map task runs one on its own")
}

package api

import (
	"context"
	"log/slog"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

const recipeFlowRuns = 40

// recipeFlows reads each model recipe of the family with its live schedules, its paused flows and its newest runs; a
// recipe that cannot be read is left out of the Pipeline tab, never failing it.
func (s *Server) recipeFlows(ctx context.Context, family string) []pipeline.RecipeFlow {
	d := s.deps.Recipes
	if d.Store == nil {
		return nil
	}
	list, err := d.Store.List(ctx, family)
	if err != nil {
		slog.WarnContext(ctx, "list recipes for the pipeline failed", "family", family, "error", err)
		return nil
	}
	out := make([]pipeline.RecipeFlow, 0, len(list))
	for _, sum := range list {
		rf, err := s.recipeFlow(ctx, d, sum)
		if err != nil {
			slog.WarnContext(ctx, "read a recipe for the pipeline failed", "recipe", sum.RecipeID, "error", err)
			continue
		}
		out = append(out, rf)
	}
	return out
}

func (s *Server) recipeFlow(ctx context.Context, d RecipeDeps, sum mr.Summary) (pipeline.RecipeFlow, error) {
	rf := pipeline.RecipeFlow{ID: sum.RecipeID, Title: sum.Title, Schedules: map[string]string{}, Paused: map[string]bool{}}
	if live, err := d.Store.GetLive(ctx, sum.RecipeID); err == nil {
		v, err := d.Store.GetVersion(ctx, sum.RecipeID, live.RecipeVersion)
		if err != nil {
			return rf, err
		}
		r, err := v.Recipe()
		if err != nil {
			return rf, err
		}
		train, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
		score, _ := mr.Settings[mr.ScoreSettings](r.Block(mr.BlockScore))
		rf.Schedules[mr.FlowTrain], rf.Schedules[mr.FlowScore] = train.Schedule, score.Schedule
	}
	for _, flow := range []string{mr.FlowTrain, mr.FlowScore} {
		if f, err := d.Store.GetFails(ctx, sum.RecipeID, flow); err == nil && f.Paused {
			rf.Paused[flow] = true
		}
	}
	runs, err := d.Store.Runs(ctx, sum.RecipeID, recipeFlowRuns)
	rf.Runs = runs
	return rf, err
}

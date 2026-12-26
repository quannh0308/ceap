package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// learnedSource names where a learned row's numbers come from, so every number on Models says which model made it.
func learnedSource(row *gen.ModelRow) string {
	if row.Version != nil && *row.Version > 0 {
		return fmt.Sprintf("These numbers are from model %d, the model CEAP learned on its own for this data.", *row.Version)
	}
	return "These numbers are from the first model CEAP learned on its own for this data."
}

// recipeTrainedNote is what a recipe that trains the same model as a learned row has trained since, by one rule for
// the Models row and the model page: the recipe, its newest model's version and day, and that model's numbers, which
// are the numbers its recipe page shows. "" when no recipe of the family trains this model.
func (s *Server) recipeTrainedNote(ctx context.Context, row *gen.ModelRow) string {
	d := s.deps.Recipes
	family := derefText(row.Family)
	if d.Store == nil || family == "" || strings.HasPrefix(row.Ref, "recipe:") || recipeOfLink(row.Link) != "" {
		return ""
	}
	list, f, err := s.familyRecipes(ctx, d, family)
	if err != nil {
		return ""
	}
	for i := range list {
		sum := list[i]
		if sum.Hidden || isTestRecipe(sum.RecipeID, sum.Title) {
			continue
		}
		if lr, ok := liveOf1(ctx, d, sum); !ok || familyRef(lr.Ref, family) != row.Ref {
			continue
		}
		if note := s.trainedSince(ctx, d, sum.RecipeID, plainTitle(f, sum.Title)); note != "" {
			return note
		}
	}
	return ""
}

// trainedSince says one recipe's newest model and its numbers, and why its newest learn run failed when it did.
func (s *Server) trainedSince(ctx context.Context, d RecipeDeps, recipeID, title string) string {
	failure := s.recipeLearnFailure(ctx, d, recipeID)
	models, err := d.Store.Models(ctx, recipeID)
	if err != nil || len(models) == 0 {
		if failure != "" {
			return fmt.Sprintf("Its recipe %q has trained no model: %s", title, failure)
		}
		return ""
	}
	m := slices.MaxFunc(models, func(a, b mr.Model) int { return a.Version - b.Version })
	metric := s.championMetric(ctx, d, recipeID, m.Version)
	if metric == "" {
		if failure != "" {
			return fmt.Sprintf("Its recipe %q made model %d on %s and recorded no measure for it. %s", title, m.Version, m.TrainedAt.UTC().Format("2 January 2006"), failure)
		}
		return ""
	}
	state := map[bool]string{true: "passed its check", false: "did not pass its check"}[m.Passed]
	note := fmt.Sprintf("Its recipe %q trained model %d on %s, which %s: %s; the recipe page shows that model.",
		title, m.Version, m.TrainedAt.UTC().Format("2 January 2006"), state, metric)
	if strings.HasPrefix(failure, "Its newest learn run failed") {
		note += " " + failure
	}
	return note
}

// recipeLearnFailure says why a recipe's newest learn run failed, on any engine, as its recipe page says it, or "".
func (s *Server) recipeLearnFailure(ctx context.Context, d RecipeDeps, recipeID string) string {
	stored, err := d.Store.Runs(ctx, recipeID, 10)
	if err != nil {
		return ""
	}
	runs := make([]gen.RecipeRun, 0, len(stored))
	for i := range stored {
		out := recipeRunOf(stored[i], runWords{})
		if stored[i].Flow == mr.FlowTrain {
			s.readJudge(ctx, d, &stored[i], &out, true)
		}
		runs = append(runs, out)
	}
	if why, failed := newestLearnFailure(runs); failed {
		return "Its newest learn run failed: " + why
	}
	if judge, failed := latestJudge(runs); failed {
		return "Its newest learn run kept no model: " + lowerFirst(judgeReason(judge))
	}
	return ""
}

// sourceModelRows says on each learned row which model its numbers come from, and what a recipe training the same
// model has trained since, so Models and the recipe page never show two sets of numbers for one model unexplained.
func (s *Server) sourceModelRows(ctx context.Context, rows []gen.ModelRow) []gen.ModelRow {
	notes := inOrder(len(rows), func(i int) string { return s.recipeTrainedNote(ctx, &rows[i]) })
	for i := range rows {
		r := &rows[i]
		if strings.HasPrefix(r.Ref, "recipe:") || recipeOfLink(r.Link) != "" || r.Path == "program" {
			continue
		}
		r.Verdict = strings.TrimSpace(r.Verdict + " " + learnedSource(r) + " " + notes[i])
	}
	return rows
}

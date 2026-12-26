package api

import (
	"context"
	"log/slog"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/brain"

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
	list, f, err := s.familyRecipes(ctx, d, family)
	if err != nil {
		slog.WarnContext(ctx, "list recipes for the pipeline failed", "family", family, "error", err)
		return nil
	}
	out := make([]pipeline.RecipeFlow, 0, len(list))
	kept := sameTitleKept(ctx, d, f, list)
	for _, sum := range list {
		_, same := kept[sum.RecipeID]
		sum.Title = plainTitle(f, sum.Title)
		rf, err := s.recipeFlow(ctx, d, sum)
		rf.Hidden = rf.Hidden || same
		if err != nil {
			slog.WarnContext(ctx, "read a recipe for the pipeline failed", "recipe", sum.RecipeID, "error", err)
			continue
		}
		out = append(out, rf)
	}
	return out
}

func (s *Server) recipeFlow(ctx context.Context, d RecipeDeps, sum mr.Summary) (pipeline.RecipeFlow, error) {
	rf := pipeline.RecipeFlow{ID: sum.RecipeID, Title: sum.Title, Test: isTestRecipe(sum.RecipeID, sum.Title), Hidden: sum.Hidden || missingData(ctx, d, sum.RecipeID) != "", Schedules: map[string]string{}, Paused: map[string]bool{}}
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
		rf.Refused = s.refusedOutcome(ctx, r.Family, train.Model, live.Champion.Version)
		rf.Units, rf.Rules = s.rowsNoun(ctx, r), filterRules(r)
	} else {
		rf.Units, rf.Draft = s.draftUnits(ctx, d, sum.RecipeID), true
	}
	for _, flow := range []string{mr.FlowTrain, mr.FlowScore} {
		if f, err := d.Store.GetFails(ctx, sum.RecipeID, flow); err == nil && f.Paused {
			rf.Paused[flow] = true
		}
	}
	runs, err := d.Store.Runs(ctx, sum.RecipeID, recipeFlowRuns)
	rf.Runs, rf.Trained = runs, trainedOn(ctx, d, sum.RecipeID, runs)
	return rf, err
}

// trainedOn is what trained a recipe's newest train run, so the Pipeline draws the train step on the backend the run
// used: by its model's own record, else, for a run that kept no model, by its train block's record of its candidates;
// it is empty when neither says.
func trainedOn(ctx context.Context, d RecipeDeps, recipeID string, runs []mr.Run) pipeline.Trained {
	var newest *mr.Run
	for i := range runs {
		r := &runs[i]
		if r.Flow == mr.FlowTrain && r.Input.Mode != mr.ModeSingle && (newest == nil || r.StartedAt.After(newest.StartedAt)) {
			newest = r
		}
	}
	if newest == nil {
		return pipeline.Trained{}
	}
	if newest.TrainedVersion() != 0 {
		if m, err := d.Store.GetModel(ctx, recipeID, newest.TrainedVersion()); err == nil && m.Backend != "" {
			_, job, _ := strings.Cut(m.JobArn, "/")
			return pipeline.Trained{RunID: newest.RunID, Backend: m.Backend, Job: job}
		}
	}
	return candidatesTrained(*newest)
}

// candidatesTrained is what trained a run that kept no model, by its train block's own record of its candidates: one
// backend for all of them, and its job when there was one. Candidates on more than one backend name none.
func candidatesTrained(run mr.Run) pipeline.Trained {
	ran := run.Blocks[mr.BlockTrain].RanOf()
	if len(ran.Backends) != 1 {
		return pipeline.Trained{}
	}
	t := pipeline.Trained{RunID: run.RunID, Backend: ran.Backends[0]}
	if len(ran.Jobs) == 1 {
		t.Job = ran.Jobs[0]
	}
	return t
}

// filterRules are a recipe's filter rules by name, so a set-aside reason reads by what its rule checks.
func filterRules(r mr.Recipe) map[string]string {
	filter, _ := mr.Settings[mr.FilterSettings](r.Block(mr.BlockFilter))
	out := map[string]string{}
	for _, rule := range filter.Rules {
		out[rule.Name] = rule.Rule
	}
	return out
}

// draftUnits names the units of a recipe that is not live yet, from its first version.
func (s *Server) draftUnits(ctx context.Context, d RecipeDeps, recipeID string) string {
	v, err := d.Store.GetVersion(ctx, recipeID, 1)
	if err != nil {
		return ""
	}
	r, err := v.Recipe()
	if err != nil {
		return ""
	}
	return s.rowsNoun(ctx, r)
}

// refusedOutcome is why CEAP refused the last run of a migrated outcome that has no model yet, or "".
func (s *Server) refusedOutcome(ctx context.Context, family, outcome string, champion int) string {
	if champion > 0 || outcome == "" || strings.Contains(outcome, "@") || s.deps.Home.Blobs == nil {
		return ""
	}
	st, _, err := brain.ReadOutcome(ctx, s.deps.Home.Blobs, family, outcome)
	if err != nil || st.Latest == nil || st.Latest.State != "refused" || len(st.Champion) > 0 {
		return ""
	}
	return st.Latest.Reason
}

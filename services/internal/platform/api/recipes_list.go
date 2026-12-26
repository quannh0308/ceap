package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var metricWords = []struct{ key, words string }{
	{"wape", "WAPE"}, {"auc", "AUC"}, {"pr_auc", "PR-AUC"}, {"mae", "MAE"}, {"rmse", "RMSE"}, {"gain", "gain"},
}

// fillSummary adds the recipe's unit, its champion's measured error, the size of its newest target list and its state
// line, by the same rule as the recipe page.
func (s *Server) fillSummary(ctx context.Context, d RecipeDeps, f home.Family, row *gen.RecipeSummary) []string {
	shown := 0
	if row.Live != nil {
		shown = row.Live.RecipeVersion
	}
	if shown == 0 {
		if n, err := d.Store.NextVersion(ctx, row.RecipeId); err == nil {
			shown = n - 1
		}
	}
	v, err := d.Store.GetVersion(ctx, row.RecipeId, shown)
	if err != nil {
		return nil
	}
	r, err := v.Recipe()
	if err != nil {
		return nil
	}
	markProposed(v, row)
	if r.Unit.Kind != "" {
		unit, kind := cmpText(r.Unit.Kind == mr.UnitDataset, mr.UnitDataset, s.unitNoun(ctx, f, r)), r.Unit.Kind
		row.Unit, row.UnitKind = &unit, &kind
	}
	runs := s.summaryRuns(ctx, d, f, r, shown, row)
	if row.Live != nil && row.Live.ModelVersion > 0 && row.ChampionMetric == nil {
		if m := s.championMetric(ctx, d, row.RecipeId, row.Live.ModelVersion); m != "" {
			row.ChampionMetric = &m
		}
	}
	facts := s.modelFactsOf(ctx, d, f, r, row.Live)
	state := stateWords(r, row.Live, runs, facts)
	row.State = &state
	return stateHits(state, facts)
}

// summaryRuns are the runs a recipe's list row is read from: its own runs, or a finder recipe's finder runs, whose
// latest check also gives the row its live model result.
func (s *Server) summaryRuns(ctx context.Context, d RecipeDeps, f home.Family, r mr.Recipe, version int, row *gen.RecipeSummary) []gen.RecipeRun {
	var out []gen.RecipeRun
	words := runWordsOf(r, s.unitNoun(ctx, f, r))
	if runs, err := d.Store.Runs(ctx, row.RecipeId, 20); err == nil {
		if n, ok := lastListSize(runs); ok {
			row.LastListSize = &n
		}
		for i := range runs {
			out = append(out, recipeRunOf(runs[i], words))
		}
	}
	if _, _, finder := finderOf(r); !finder {
		return out
	}
	finderRuns, err := s.readFinderRuns(ctx, f, r, version)
	if err != nil {
		return out
	}
	if line, failed := latestJudge(finderRuns); line != "" && !failed {
		m := plain.Text(strings.TrimSuffix(strings.TrimPrefix(line, "Passed its check: "), "."))
		row.ChampionMetric = &m
	}
	return append(out, finderRuns...)
}

// lastListSize is the number of units the newest passed score run put on its target list.
func lastListSize(runs []mr.Run) (int, bool) {
	slices.SortStableFunc(runs, func(a, b mr.Run) int { return b.StartedAt.Compare(a.StartedAt) })
	for i := range runs {
		r := &runs[i]
		if r.Flow != mr.FlowScore || r.Input.Mode == mr.ModeSingle {
			continue
		}
		for _, b := range []string{mr.BlockArm, mr.BlockSelect} {
			if st, ok := r.Blocks[b]; ok && (st.State == "passed" || st.State == "carried") {
				return int(st.Out), true
			}
		}
	}
	return 0, false
}

// championMetric reads the judge output of the champion model and says its measured error in words.
func (s *Server) championMetric(ctx context.Context, d RecipeDeps, recipeID string, model int) string {
	return plain.Text(s.rawChampionMetric(ctx, d, recipeID, model))
}

// rawChampionMetric is the champion's measured error as its judge wrote it.
func (s *Server) rawChampionMetric(ctx context.Context, d RecipeDeps, recipeID string, model int) string {
	m, err := d.Store.GetModel(ctx, recipeID, model)
	if err != nil || m.JudgeKey == "" || d.Outputs == nil {
		return ""
	}
	raw, err := d.Outputs.ReadOutput(ctx, m.JudgeKey)
	if err != nil {
		return ""
	}
	if main, fm, ok := readForecastJudge(raw); ok {
		if !fm.Passed {
			return "uses last week's pattern on " + main
		}
		b := bandsInOrder(fm)[0]
		return fmt.Sprintf("WAPE %.1f%% on %s, days %s", 100*b.WAPE, main, b.Days)
	}
	var env struct {
		Data struct {
			Metrics map[string]any `json:"metrics"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return ""
	}
	return metricLine(numbersOf(env.Data.Metrics))
}

// numbersOf keeps the numbers of a judge's metrics; a classify judge also stores its verdict and failed bars there.
func numbersOf(metrics map[string]any) map[string]float64 {
	out := map[string]float64{}
	for k, v := range metrics {
		if f, ok := v.(float64); ok {
			out[k] = f
		}
	}
	return out
}

func metricLine(metrics map[string]float64) string {
	for _, w := range metricWords {
		if v, ok := metrics[w.key]; ok {
			if w.key == "wape" || w.key == "gain" {
				return fmt.Sprintf("%s %.1f%%", w.words, v*100)
			}
			return fmt.Sprintf("%s %.3g", w.words, v)
		}
	}
	return ""
}

// markProposed marks a recipe the filer proposed that no person has approved yet.
func markProposed(v mr.Version, row *gen.RecipeSummary) {
	if row.Live != nil || v.MadeHow != mr.MadeHowFiler {
		return
	}
	yes := true
	why := fmt.Sprintf("CEAP proposed this recipe on %s from its own reading of your data. Nothing runs or is sent until you approve it; "+
		"approving makes version %d live and starts its first run.", v.At.UTC().Format("2 January 2006"), v.Version)
	row.Proposed, row.ProposedWhy = &yes, &why
}

package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var metricWords = []struct{ key, words string }{
	{"wape", "WAPE"}, {"auc", "AUC"}, {"pr_auc", "PR-AUC"}, {"mae", "MAE"}, {"rmse", "RMSE"}, {"gain", "gain"},
}

// fillSummary adds the recipe's unit, its champion's measured error and the size of its newest target list.
func (s *Server) fillSummary(ctx context.Context, d RecipeDeps, row *gen.RecipeSummary) {
	shown := 0
	if row.Live != nil {
		shown = row.Live.RecipeVersion
	}
	if shown == 0 {
		if n, err := d.Store.NextVersion(ctx, row.RecipeId); err == nil {
			shown = n - 1
		}
	}
	if v, err := d.Store.GetVersion(ctx, row.RecipeId, shown); err == nil {
		if r, err := v.Recipe(); err == nil && r.Unit.Kind != "" {
			unit := strings.ReplaceAll(r.Unit.Kind, "_", "-")
			row.Unit = &unit
		}
	}
	if runs, err := d.Store.Runs(ctx, row.RecipeId, 20); err == nil {
		if n, ok := lastListSize(runs); ok {
			row.LastListSize = &n
		}
	}
	if row.Live != nil && row.Live.ModelVersion > 0 {
		if m := s.championMetric(ctx, d, row.RecipeId, row.Live.ModelVersion); m != "" {
			row.ChampionMetric = &m
		}
	}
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

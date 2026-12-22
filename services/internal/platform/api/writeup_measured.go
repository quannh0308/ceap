package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

type judgeBand struct {
	Gain float64 `json:"gain"`
	Wape float64 `json:"wape"`
}

type judgeMeasure struct {
	Bands  map[string]judgeBand `json:"bands"`
	Passed bool                 `json:"passed"`
}

type forecastJudge struct {
	Data struct {
		Kind    string                     `json:"kind"`
		Main    string                     `json:"main"`
		Metrics map[string]json.RawMessage `json:"metrics"`
	} `json:"data"`
}

// readForecastJudge reads the main measure of a forecast judge output; ok is false for any other judge.
func readForecastJudge(raw []byte) (string, judgeMeasure, bool) {
	var j forecastJudge
	if json.Unmarshal(raw, &j) != nil || j.Data.Kind != mr.PurposeForecast || j.Data.Main == "" {
		return "", judgeMeasure{}, false
	}
	var m judgeMeasure
	if json.Unmarshal(j.Data.Metrics[j.Data.Main], &m) != nil || len(m.Bands) == 0 {
		return "", judgeMeasure{}, false
	}
	return j.Data.Main, m, true
}

// bandsInOrder lists a measure's bands by their first day ahead, such as 1-7 before 8-14.
func bandsInOrder(m judgeMeasure) []writeup.MeasuredBand {
	out := make([]writeup.MeasuredBand, 0, len(m.Bands))
	for days, b := range m.Bands {
		out = append(out, writeup.MeasuredBand{Days: days, WAPE: b.Wape, Gain: b.Gain})
	}
	first := func(days string) int {
		n, _ := strconv.Atoi(strings.SplitN(days, "-", 2)[0])
		return n
	}
	slices.SortFunc(out, func(a, b writeup.MeasuredBand) int { return first(a.Days) - first(b.Days) })
	return out
}

// addMeasured puts each live forecast recipe's measured error, from its champion's judge output, into the brief's
// inputs; a recipe whose output cannot be read is left out, never failing the brief.
func (s *Server) addMeasured(ctx context.Context, family string, in *writeup.Inputs) {
	d := s.deps.Recipes
	if d.Store == nil || d.Outputs == nil {
		return
	}
	list, err := d.Store.List(ctx, family)
	if err != nil {
		slog.WarnContext(ctx, "list recipes for the brief failed", "family", family, "error", err)
		return
	}
	for _, sum := range list {
		if sum.Hidden || writeup.TestWork(sum.RecipeID, sum.Title) {
			continue
		}
		if m, ok := s.measuredOf(ctx, d, family, sum); ok {
			in.Measured = append(in.Measured, m)
		}
	}
}

type classifyJudge struct {
	Data struct {
		Kind    string `json:"kind"`
		Passed  bool   `json:"passed"`
		Metrics struct {
			AUC     float64 `json:"auc"`
			RuleAUC float64 `json:"rule_auc"`
			Rare    bool    `json:"rare"`
		} `json:"metrics"`
	} `json:"data"`
}

// readClassifyJudge reads how well a live classify model ranks against its rule; ok is false for any other judge or a
// rare outcome, whose judge reads by PR-AUC.
func readClassifyJudge(raw []byte) (writeup.Ranked, bool) {
	var j classifyJudge
	if json.Unmarshal(raw, &j) != nil || j.Data.Kind != mr.PurposeClassify || j.Data.Metrics.AUC == 0 || j.Data.Metrics.Rare {
		return writeup.Ranked{}, false
	}
	return writeup.Ranked{AUC: j.Data.Metrics.AUC, RuleAUC: j.Data.Metrics.RuleAUC}, true
}

// measuredSince is whether a live forecast recipe's pointer moved after the brief was written, so the hourly sweep
// writes the brief again with the new measured error.
func (s *Server) measuredSince(ctx context.Context, family, writtenAt string) bool {
	d := s.deps.Recipes
	at, err := time.Parse(time.RFC3339, writtenAt)
	if d.Store == nil || err != nil {
		return false
	}
	list, err := d.Store.List(ctx, family)
	if err != nil {
		return false
	}
	for _, sum := range list {
		if live, err := d.Store.GetLive(ctx, sum.RecipeID); err == nil && live.Champion.Version > 0 && live.AcceptedAt.After(at) {
			return true
		}
	}
	return false
}

func (s *Server) measuredOf(ctx context.Context, d RecipeDeps, family string, sum mr.Summary) (writeup.Measured, bool) {
	recipeID := sum.RecipeID
	live, err := d.Store.GetLive(ctx, recipeID)
	if err != nil || live.Champion.Version == 0 {
		return writeup.Measured{}, false
	}
	model, err := d.Store.GetModel(ctx, recipeID, live.Champion.Version)
	if err != nil || model.JudgeKey == "" {
		return writeup.Measured{}, false
	}
	raw, err := d.Outputs.ReadOutput(ctx, model.JudgeKey)
	if err != nil {
		return writeup.Measured{}, false
	}
	link := "/data/" + family + "/recipes/" + recipeID
	if r, ok := readClassifyJudge(raw); ok {
		r.Title = sum.Title
		return writeup.Measured{Recipe: recipeID, Measure: "rank", Ranked: &r, Passed: true, Link: link}, true
	}
	main, m, ok := readForecastJudge(raw)
	if !ok {
		return writeup.Measured{}, false
	}
	unit := "zone-hour"
	if v, err := d.Store.GetVersion(ctx, recipeID, live.RecipeVersion); err == nil {
		if r, err := v.Recipe(); err == nil && r.Unit.Kind != "" {
			unit = strings.ReplaceAll(r.Unit.Kind, "_", "-")
		}
	}
	return writeup.Measured{Recipe: recipeID, Measure: main, Unit: unit, Bands: bandsInOrder(m), Passed: m.Passed,
		Link: "/data/" + family + "/recipes/" + recipeID}, true
}

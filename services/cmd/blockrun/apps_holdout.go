package main

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const pastRunsRead = 50

// holdoutCase is what the holdout test of a select app reads: the live recipe, a past practice score run of it and the
// units its filter kept, which the app and the default both pick from.
type holdoutCase struct {
	live  mr.Recipe
	past  mr.Run
	units []Unit
}

// holdoutHandler runs the trial of an experiment whose proposal swaps in a code select: the app picks from the kept
// units of a past practice run, and CEAP compares the outcome of its picks with the default select's on the same rows.
// Any other experiment keeps its own trial.
func holdoutHandler(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if err := apps.ready(ctx); err != nil {
		return runner.Handler{}, false, err
	}
	live, err := liveRecipeOf(ctx, in.Flow.RecipeID)
	if err != nil {
		return runner.Handler{}, false, err
	}
	proposed := in.Recipe.Block(mr.BlockSelect)
	a, _ := json.Marshal(proposed)
	c, _ := json.Marshal(live.Block(mr.BlockSelect))
	if proposed.Source != mr.SourceCode || bytes.Equal(a, c) {
		return runner.Handler{}, false, nil
	}
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockSelect, proposed.App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	hc, err := readHoldoutCase(ctx, in.Flow.RecipeID, live)
	if err != nil {
		return runner.Handler{}, false, err
	}
	if err := writeCopy(ctx, in, hc.units, live.Block(mr.BlockSelect).Settings); err != nil {
		return runner.Handler{}, false, err
	}
	return appGlue(in, b, ba, len(hc.units), func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		return collectHoldout(ctx, in, b, hc)
	}), true, nil
}

func liveRecipeOf(ctx context.Context, recipeID string) (mr.Recipe, error) {
	ptr, err := apps.store.GetLive(ctx, recipeID)
	if err != nil {
		return mr.Recipe{}, permanent("an app is tested against the live version, and this recipe has none: %v", err)
	}
	v, err := apps.store.GetVersion(ctx, recipeID, ptr.RecipeVersion)
	if err != nil {
		return mr.Recipe{}, err
	}
	return v.Recipe()
}

// readHoldoutCase finds the newest passed practice score run of the live recipe with a past origin and reads the
// units its filter kept, held zones left out.
func readHoldoutCase(ctx context.Context, recipeID string, live mr.Recipe) (holdoutCase, error) {
	runs, err := apps.store.Runs(ctx, recipeID, pastRunsRead)
	if err != nil {
		return holdoutCase{}, transient(err)
	}
	for i := range runs {
		r := runs[i]
		st, ok := r.Blocks[mr.BlockFilter]
		if r.Flow != mr.FlowScore || r.Input.Mode != mr.ModePractice || r.State != mr.RunPassed || !ok || st.OutputKey == "" {
			continue
		}
		var env runner.Envelope
		if err := world.Lake.GetJSON(ctx, st.OutputKey, &env); err != nil {
			return holdoutCase{}, err
		}
		units, err := readUnits(ctx, env.Data, "kept")
		if err != nil {
			return holdoutCase{}, err
		}
		if live.Unit.Kind == mr.UnitZoneHour {
			pairs, err := apps.store.GetPairs(ctx, recipeID, r.Input.RecipeVersion)
			if err != nil {
				return holdoutCase{}, permanent("the past run's pairs are not stored: %v", err)
			}
			held, _ := heldPairs(pairs, units)
			units = inTreatedZones(units, held)
		}
		return holdoutCase{live: live, past: r, units: units}, nil
	}
	return holdoutCase{}, permanent("the holdout test needs a passed practice score run of the live version on a past day; run one first")
}

// defaultPicks are what the live select picks from the same units.
func defaultPicks(hc holdoutCase) ([]Unit, error) {
	s, err := mr.Settings[mr.SelectSettings](hc.live.Block(mr.BlockSelect))
	if err != nil {
		return nil, permanent("select settings: %v", err)
	}
	if s.Rule == mr.SelectPeak {
		return nil, permanent("the holdout test compares rule-based picks; a peak push is tested by its practice measure")
	}
	return pickByRule(hc.units, s)
}

// outcomes are the outcome of each unit after the past run's day: 1 or 0 for a person who orders again in the
// window, the actual rides of a zone-hour.
func outcomes(ctx context.Context, hc holdoutCase) (outcome map[string]float64, metric string, err error) {
	day := asOf(hc.past.Input)
	if hc.live.Unit.Kind == mr.UnitZoneHour {
		from, _ := time.Parse(time.DateOnly, day)
		rows, err := world.Lake.Query(ctx, actualsSQL(hc.live.Family, 0, day, from.AddDate(0, 0, 14).Format(time.DateOnly)))
		if err != nil {
			return nil, "", err
		}
		return readActuals(rows), "rides per pick", nil
	}
	s, _ := mr.Settings[mr.MeasureSettings](hc.live.Block(mr.BlockMeasure))
	window := cmp.Or(s.WindowDays, DefaultWindowDays)
	buyers, ok, err := buyersAfter(ctx, hc.live, day, window)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "", permanent("the holdout test reads no outcome for this recipe yet")
	}
	out := map[string]float64{}
	for j := range hc.units {
		if buyers[hc.units[j].Key] {
			out[hc.units[j].Key] = 1
		} else {
			out[hc.units[j].Key] = 0
		}
	}
	return out, fmt.Sprintf("share of picks who order again within %d days", window), nil
}

// PickValue is the mean outcome of the picks that have one, with its variance and count.
func PickValue(picks []Unit, outcome map[string]float64) (mean, variance float64, n int) {
	var vals []float64
	for j := range picks {
		if v, ok := outcome[picks[j].Key]; ok {
			vals = append(vals, v)
		}
	}
	if len(vals) == 0 {
		return 0, 0, 0
	}
	for _, v := range vals {
		mean += v
	}
	mean /= float64(len(vals))
	for _, v := range vals {
		variance += (v - mean) * (v - mean)
	}
	if len(vals) > 1 {
		variance /= float64(len(vals) - 1)
	}
	return mean, variance, len(vals)
}

// GapLow is the lower end of the 95% interval of the app's mean outcome less the default's.
func GapLow(mine, base, mineVar, baseVar float64, mineN, baseN int) float64 {
	if mineN == 0 || baseN == 0 {
		return math.Inf(-1)
	}
	return mine - base - 1.96*math.Sqrt(mineVar/float64(mineN)+baseVar/float64(baseN))
}

func collectHoldout(ctx context.Context, in *runner.BlockInput, b app.BlockBundle, hc holdoutCase) (runner.Output, error) {
	picked, about, err := appPicks(ctx, in, hc.units, b)
	if err != nil {
		return runner.Output{}, err
	}
	def, err := defaultPicks(hc)
	if err != nil {
		return runner.Output{}, err
	}
	budget := len(def)
	picked = picked[:min(budget, len(picked))]
	outcome, metric, err := outcomes(ctx, hc)
	if err != nil {
		return runner.Output{}, err
	}
	am, av, an := PickValue(picked, outcome)
	dm, dv, dn := PickValue(def, outcome)
	low := GapLow(am, dm, av, dv, an, dn)
	if math.IsInf(low, -1) {
		low = -1
	}
	trial := map[string]any{"trial": 1, "settings": map[string]any{"block": mr.BlockSelect, "app": b.App, "sha256": b.SHA256}, "metric": metric,
		"value": round4(am), "live": round4(dm), "gapLow": round4(low), "costUsd": appGlueUSD}
	data := map[string]any{"trials": []any{trial}, "costSoFar": appGlueUSD, "app": about,
		"holdout": map[string]any{"pastRun": hc.past.RunID, "asOf": asOf(hc.past.Input), "units": len(hc.units), "budget": budget, "appPicked": an, "defaultPicked": dn}}
	verdict := "passes"
	if low <= 0 {
		verdict = "does not pass"
	}
	words := fmt.Sprintf("The app %s passed the select contract check. On the %d units kept on %s, at a budget of %d picks, its picks reach %.4f (%s) against %.4f for the live select; the gap's lower bound %+.4f %s the holdout test.",
		b.App, len(hc.units), asOf(hc.past.Input), budget, am, metric, dm, low, verdict)
	return runner.Output{Data: data, Counts: runner.Counts{In: int64(len(hc.units)), Out: int64(len(picked))}, Sentence: words, CostUSD: appGlueUSD}, nil
}

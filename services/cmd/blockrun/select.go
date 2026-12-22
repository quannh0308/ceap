package main

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func selectHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runSelect} }

func runSelect(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	units, err := readUnits(ctx, data, "kept")
	if err != nil {
		return runner.Output{}, err
	}
	s, err := mr.Settings[mr.SelectSettings](b.Recipe.Block(mr.BlockSelect))
	if err != nil {
		return runner.Output{}, permanent("select settings: %v", err)
	}
	held, dropped, err := zoneHeld(ctx, b, data, units)
	if err != nil {
		return runner.Output{}, err
	}
	var picked []Unit
	if s.Rule == mr.SelectPeak {
		picked = pickPeaks(units, held)
	} else if picked, err = pickByRule(inTreatedZones(units, held), s); err != nil {
		return runner.Output{}, err
	}
	for i := range picked {
		picked[i].Rank, picked[i].Reason = i+1, pickReason(b.Recipe, picked[i])
	}
	key, err := writeUnits(ctx, b, "picked", picked)
	if err != nil {
		return runner.Output{}, err
	}
	out := map[string]any{"picked": tableRef(lakeTable(b.Recipe.Family, "picked", b.Recipe.RecipeID), key), "pickedCount": len(picked),
		"rule": s.Rule, "droppedPairs": orEmpty(dropped)}
	words := fmt.Sprintf("Picked %d of %d %s by the %s rule.", len(picked), len(units), mr.UnitPlural(b.Recipe.Unit.Kind), strings.ReplaceAll(s.Rule, "_", " "))
	if len(dropped) > 0 {
		words += fmt.Sprintf(" %d pairs were dropped because a zone left the zone set.", len(dropped))
	}
	return runner.Output{Data: out, Counts: runner.Counts{In: int64(len(units)), Out: int64(len(picked))}, Sentence: words}, nil
}

// zoneHeld are the held pairs of a zone-hour recipe, from its stored pairs and the zones its filter saw; a person
// unit has none.
func zoneHeld(ctx context.Context, b *runner.BlockInput, data map[string]any, units []Unit) (held map[string]string, dropped []string, err error) {
	if b.Recipe.Unit.Kind != mr.UnitZoneHour {
		return nil, nil, nil
	}
	v, err := b.Side("pairs")
	if err != nil {
		return nil, nil, err
	}
	pairs, err := readPairs(v)
	if err != nil {
		return nil, nil, err
	}
	rejected, err := readUnits(ctx, data, "rejects")
	if err != nil {
		return nil, nil, err
	}
	held, dropped = heldPairs(pairs, append(slices.Clone(units), rejected...))
	return held, dropped, nil
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// inTreatedZones keeps the zone-hours of the treated zones of the held pairs, so every pick has a held twin; a
// person unit has no pairs and keeps every unit.
func inTreatedZones(units []Unit, held map[string]string) []Unit {
	if held == nil {
		return units
	}
	return slices.DeleteFunc(slices.Clone(units), func(u Unit) bool { return held[u.Zone] == "" })
}

// pickPeaks is the peak rule: PickPeaks on the first band, in zones that hold their stored pair, with the slot each
// pick came from kept in time order.
func pickPeaks(units []Unit, held map[string]string) []Unit {
	byKey := map[string]Unit{}
	for j := range units {
		u := units[j]
		byKey[u.Key] = u
	}
	var out []Unit
	peaks := cube.PickPeaks(forecastPoints(units), held)
	for j := range peaks {
		p := &peaks[j]
		out = append(out, byKey[fmt.Sprintf("%s#%s#%d", p.Zone, p.At.Format(time.DateOnly), p.At.Hour())])
	}
	return out
}

func pickByRule(units []Unit, s mr.SelectSettings) ([]Unit, error) {
	n := s.N
	if n <= 0 {
		n = mr.MaxSelectN
	}
	switch s.Rule {
	case mr.SelectTopN, mr.SelectBottomN:
		return firstN(ordered(units, s.Rule == mr.SelectBottomN), n), nil
	case mr.SelectTopNPerGroup, mr.SelectBottomNGroup:
		return perGroup(units, s.Group, n, s.Rule == mr.SelectBottomNGroup)
	case mr.SelectAtLeast, mr.SelectAtMost:
		if s.Threshold == nil {
			return nil, permanent("the %s rule needs a threshold", s.Rule)
		}
		t := *s.Threshold
		keep := slices.DeleteFunc(slices.Clone(units), func(u Unit) bool {
			return s.Rule == mr.SelectAtLeast && u.Score < t || s.Rule == mr.SelectAtMost && u.Score > t
		})
		return firstN(ordered(keep, s.Rule == mr.SelectAtMost), n), nil
	}
	if s.Rule == "" {
		return nil, permanent("the recipe's select block names no rule, so CEAP cannot pick; give it a rule such as the top 100 scores")
	}
	return nil, permanent("the select block does not run the %s rule yet", strings.ReplaceAll(s.Rule, "_", " "))
}

func ordered(units []Unit, lowest bool) []Unit {
	out := slices.Clone(units)
	slices.SortStableFunc(out, func(a, b Unit) int {
		if lowest {
			return cmp.Or(cmp.Compare(a.Score, b.Score), strings.Compare(a.Key, b.Key))
		}
		return cmp.Or(cmp.Compare(b.Score, a.Score), strings.Compare(a.Key, b.Key))
	})
	return out
}

func firstN(units []Unit, n int) []Unit { return units[:min(n, len(units))] }

func groupOf(u Unit, group string) (string, bool) {
	switch group {
	case "day":
		return u.Day, u.Day != ""
	case "zone", "place":
		return u.Zone, u.Zone != ""
	case "hour":
		return fmt.Sprint(u.Hour), u.Zone != ""
	}
	return "", false
}

func perGroup(units []Unit, group string, n int, lowest bool) ([]Unit, error) {
	counts := map[string]int{}
	var out []Unit
	sorted := ordered(units, lowest)
	for j := range sorted {
		u := sorted[j]
		g, ok := groupOf(u, group)
		if !ok {
			return nil, permanent("the select block groups zone-hours by day, zone or hour; %q is not one of them", group)
		}
		if counts[g] < n {
			counts[g]++
			out = append(out, u)
		}
	}
	slices.SortStableFunc(out, func(a, b Unit) int { return strings.Compare(a.Day, b.Day) })
	return out, nil
}

// pickReason says in one phrase why a unit was picked.
func pickReason(r mr.Recipe, u Unit) string {
	if r.Purpose != mr.PurposeForecast {
		return fmt.Sprintf("score %.3f", u.Score)
	}
	parts := []string{fmt.Sprintf("rides expected %s", thousands(u.Values["rides"]))}
	if s, ok := u.Values["speed"]; ok && !math.IsNaN(s) {
		parts = append(parts, fmt.Sprintf("speed %.1f mph", s))
	}
	if u.Peak {
		parts = append(parts, "busy and slow")
	}
	return strings.Join(parts, ", ")
}

func thousands(v float64) string {
	s := fmt.Sprintf("%.0f", math.Round(v))
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

package main

import (
	"context"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func armHandler() runner.Handler { return runner.Handler{Kind: runner.KindArm, Run: runArm} }

// runArm writes the target list: held twins at the same hour for zone-hours, the salted hash for person units and
// AssignArm for a migrated program. Only this block's role reads the arm secrets, and no app sees an arm.
func runArm(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	picked, err := readUnits(ctx, data, "picked")
	if err != nil {
		return runner.Output{}, err
	}
	pairs, secret, err := armInputs(b)
	if err != nil {
		return runner.Output{}, err
	}
	list, err := armList(b.Recipe, picked, pairs, secret)
	if err != nil {
		return runner.Output{}, permanent("%v", err)
	}
	key, err := writeUnits(ctx, b, "targets", list)
	if err != nil {
		return runner.Output{}, err
	}
	treated, holdout := armCounts(list)
	out := map[string]any{"targetList": tableRef(lakeTable(b.Recipe.Family, "targets", b.Recipe.RecipeID), key), "listDate": listDate(b.Flow),
		"treated": treated, "holdout": holdout}
	words := plain.Added(fmt.Sprintf("Wrote the list of %s: %d treated and %d held out.", listDate(b.Flow), treated, holdout),
		int64(len(picked)), int64(len(list)), mr.UnitPlural(b.Recipe.Unit.Kind))
	return runner.Output{Data: out, Counts: runner.Counts{In: int64(len(picked)), Out: int64(len(list))}, Sentence: words}, nil
}

// armInputs read the side input the recipe's arms need: the arm secret for salted arms, the pairs for zone-hours.
func armInputs(b *runner.BlockInput) (pairs []mr.Pair, secret []byte, err error) {
	switch b.Recipe.Arms.Kind {
	case mr.ArmsSalted:
		v, err := b.Side("armSecret")
		if err != nil {
			return nil, nil, err
		}
		secret, _ = v.([]byte)
	case mr.ArmsPairs:
		v, err := b.Side("pairs")
		if err != nil {
			return nil, nil, err
		}
		pairs, err = readPairs(v)
		return pairs, nil, err
	}
	return nil, secret, nil
}

func listDate(in mr.FlowInput) string { return in.RunDay }

func armList(r mr.Recipe, picked []Unit, pairs []mr.Pair, secret []byte) ([]Unit, error) {
	picks := make([]mr.Pick, 0, len(picked))
	byKey := make(map[string]Unit, len(picked))
	for j := range picked {
		u := picked[j]
		picks = append(picks, mr.Pick{UnitKey: u.Key, Score: u.Score, Rank: u.Rank, Reason: u.Reason, Zone: u.Zone, Day: u.Day, Hour: u.Hour})
		byKey[u.Key] = u
	}
	rows, err := mr.ArmRows(r, picks, pairs, secret)
	if err != nil {
		return nil, err
	}
	out := make([]Unit, 0, len(rows))
	var last Unit
	for _, row := range rows {
		u, ok := byKey[row.UnitKey]
		if ok {
			last = u
		} else {
			u = Unit{Key: row.UnitKey, Zone: zoneOf(row.UnitKey), Day: last.Day, Hour: last.Hour, At: last.At, Origin: last.Origin, Band: last.Band}
		}
		u.Arm, u.Rank = row.Arm, row.Rank
		if row.Arm == mr.ArmHoldout {
			u.Rank = 0
		}
		out = append(out, u)
	}
	return out, nil
}

func zoneOf(key string) string {
	for i := range len(key) {
		if key[i] == '#' {
			return key[:i]
		}
	}
	return key
}

func armCounts(list []Unit) (treated, holdout int) {
	for i := range list {
		if list[i].Arm == mr.ArmTreated {
			treated++
		} else {
			holdout++
		}
	}
	return treated, holdout
}

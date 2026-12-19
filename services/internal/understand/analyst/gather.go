package analyst

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// monthKey is the grain and the month expression a cube shape keeps per month; a snapshot has no time.
var monthKey = map[string][2]string{
	cube.ShapeTrip:        {"month", "c.month"},
	cube.ShapeTransaction: {"day", "c.month"},
	cube.ShapeLog:         {"hour_level", "substr(c.day, 1, 7)"},
}

// Gather reads the brief's numbers for one dataset: the cube's months and years, and the judged outputs of the
// segments, anomaly and change finders. A finder that has no output yet adds nothing.
func (k *Checker) Gather(ctx context.Context, in *Inputs) error {
	t := k.cubeTable(in.Dataset)
	if t == nil {
		return fmt.Errorf("the scope holds no cube of %s", in.Dataset)
	}
	cells, err := k.readMonths(ctx, t)
	var c *cannot
	if err != nil && !errors.As(err, &c) {
		return err
	}
	in.Cells = slices.Concat(cells, years(cells))
	for _, read := range []func(context.Context, *Inputs, int) error{k.readGroups, k.readFlagCounts, k.readChanges} {
		if err := read(ctx, in, t.Version); err != nil && !errors.As(err, &c) {
			return err
		}
	}
	return nil
}

func (k *Checker) cubeTable(dataset string) *askceap.Table {
	for i := range k.Scope.Tables {
		if t := &k.Scope.Tables[i]; t.Dataset == dataset && t.Cube {
			return t
		}
	}
	return nil
}

func (k *Checker) readMonths(ctx context.Context, t *askceap.Table) ([]Cell, error) {
	key, ok := monthKey[t.Shape]
	if !ok {
		return nil, nil
	}
	sel := []string{key[1], `sum(c."rows")`}
	for _, m := range t.Measures {
		sel = append(sel, fmt.Sprintf("sum(coalesce(element_at(c.sums, %s), 0))", lit(m)))
	}
	q := fmt.Sprintf(`SELECT %s FROM %q c WHERE c._dataset_version = %d AND c.grain = %s GROUP BY 1 HAVING sum(c."rows") >= %d ORDER BY 1 LIMIT 1000`,
		strings.Join(sel, ", "), t.Name, t.Version, lit(key[0]), cube.MinCellRows)
	rows, err := k.runSQL(ctx, q, false, 0)
	if err != nil {
		return nil, err
	}
	out := make([]Cell, 0, len(rows))
	for _, r := range rows {
		if len(r) < 2+len(t.Measures) {
			continue
		}
		n, _ := strconv.ParseInt(r[1], 10, 64)
		c := Cell{Grain: GrainMonth, At: r[0], Rows: n, Values: map[string]float64{}}
		for i, m := range t.Measures {
			c.Values[m], _ = strconv.ParseFloat(r[2+i], 64)
		}
		out = append(out, c)
	}
	return out, nil
}

// years sums months into whole years.
func years(months []Cell) []Cell {
	by := map[string]*Cell{}
	for _, m := range months {
		y := m.At[:min(4, len(m.At))]
		if by[y] == nil {
			by[y] = &Cell{Grain: GrainYear, At: y, Values: map[string]float64{}}
		}
		by[y].Rows += m.Rows
		for k, v := range m.Values {
			by[y].Values[k] += v
		}
	}
	out := make([]Cell, 0, len(by))
	for _, c := range by {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b Cell) int { return cmp.Compare(a.At, b.At) })
	return out
}

func finderTable(dataset, finder string) string { return `"ds_` + dataset + `__find_` + finder + `"` }

func (k *Checker) readGroups(ctx context.Context, in *Inputs, version int) error {
	q := fmt.Sprintf("SELECT entity_kind, group_id, size, centre FROM %s WHERE _dataset_version = %d AND judge_passed AND row_kind = 'group' AND entity_key IS NULL AND size >= %d LIMIT 100",
		finderTable(in.Dataset, FinderSegments), version, MinGroupSize)
	rows, err := k.runSQL(ctx, q, false, 0)
	for _, r := range rows {
		if len(r) < 4 {
			continue
		}
		g := Group{EntityKind: r[0]}
		g.ID, _ = strconv.Atoi(r[1])
		g.Size, _ = strconv.ParseInt(r[2], 10, 64)
		if json.Unmarshal([]byte(r[3]), &g.Centre) == nil {
			in.Groups = append(in.Groups, g)
		}
	}
	return err
}

func (k *Checker) readFlagCounts(ctx context.Context, in *Inputs, version int) error {
	q := fmt.Sprintf("SELECT entity_kind, flagged, eligible FROM %s WHERE _dataset_version = %d AND judge_passed AND row_kind = 'entity_summary' AND entity_key IS NULL LIMIT 20",
		finderTable(in.Dataset, FinderAnomaly), version)
	rows, err := k.runSQL(ctx, q, false, 0)
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		f := Flags{EntityKind: r[0]}
		f.Flagged, _ = strconv.ParseInt(r[1], 10, 64)
		f.Eligible, _ = strconv.ParseInt(r[2], 10, 64)
		in.Flags = append(in.Flags, f)
	}
	return err
}

func (k *Checker) readChanges(ctx context.Context, in *Inputs, version int) error {
	q := fmt.Sprintf("SELECT measure, grain, CAST(at AS varchar), before, after FROM %s WHERE _dataset_version = %d AND judge_passed AND row_kind = 'change' ORDER BY 3 LIMIT 50",
		finderTable(in.Dataset, FinderChanges), version)
	rows, err := k.runSQL(ctx, q, false, 0)
	for _, r := range rows {
		if len(r) < 5 {
			continue
		}
		c := Change{Measure: r[0], Grain: r[1], At: r[2]}
		c.Before, _ = strconv.ParseFloat(r[3], 64)
		c.After, _ = strconv.ParseFloat(r[4], 64)
		in.Changes = append(in.Changes, c)
	}
	return err
}

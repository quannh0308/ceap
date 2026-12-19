package analyst

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var (
	ident = regexp.MustCompile(`^[a-z][a-z0-9_]{0,62}$`)
	// readColumns are the columns a finder read may filter on; none of them holds a key.
	readColumns = map[string][]string{
		FinderForecast: {"series", "band", "peak", "grain"},
		FinderSegments: {"group_id", "entity_kind"},
		FinderAnomaly:  {"entity_kind"},
		FinderChanges:  {"dimension", "value", "grain", "at"},
	}
)

func lit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// runFinder reads one finder's judged output for the dataset's current version: only rows whose judge passed and
// that hold no entity key.
func (k *Checker) runFinder(ctx context.Context, f *FinderRead) (Outcome, error) {
	prefix := ""
	if f.Finder == FinderChanges {
		prefix = "p."
	}
	where, err := k.finderWhere(f, prefix)
	if err != nil {
		return Outcome{}, err
	}
	table := `"ds_` + f.Dataset + `__find_` + f.Finder + `"`
	switch f.Finder {
	case FinderForecast:
		return k.readForecast(ctx, table, where, f)
	case FinderSegments:
		return k.readGroup(ctx, table, where, f)
	case FinderAnomaly:
		return k.readFlags(ctx, table, where, f)
	}
	return k.readPart(ctx, table, where, f)
}

// finderWhere filters one version, judged rows and the read's filters, with every column named on prefix.
func (k *Checker) finderWhere(f *FinderRead, prefix string) (string, error) {
	version, ok := k.version(f.Dataset)
	if !ok || !ident.MatchString(f.Dataset) {
		return "", cannotf("CEAP may not read finder output of %q for this family", f.Dataset)
	}
	parts := []string{fmt.Sprintf("%s_dataset_version = %d", prefix, version), prefix + "judge_passed"}
	if f.Finder == FinderSegments || f.Finder == FinderAnomaly {
		parts = append(parts, "entity_key IS NULL")
	}
	if f.Measure != "" && f.Finder != FinderSegments {
		parts = append(parts, prefix+"measure = "+lit(f.Measure))
	}
	for _, x := range f.Filters {
		if !slices.Contains(readColumns[f.Finder], x.Column) || x.Op != "=" {
			return "", cannotf("a %s read may filter only with = on %s", f.Finder, strings.Join(readColumns[f.Finder], ", "))
		}
		parts = append(parts, fmt.Sprintf("CAST(%s%s AS varchar) = %s", prefix, x.Column, lit(fmt.Sprint(x.Value))))
	}
	return strings.Join(parts, " AND "), nil
}

func (k *Checker) version(dataset string) (int, bool) {
	for i := range k.Scope.Tables {
		if t := &k.Scope.Tables[i]; t.Dataset == dataset {
			return t.Version, true
		}
	}
	return 0, false
}

// readForecast compares the forecast with the same week last time over the read's series.
func (k *Checker) readForecast(ctx context.Context, table, where string, f *FinderRead) (Outcome, error) {
	if f.Measure == "" {
		return Outcome{}, cannotf("a forecast read needs its measure")
	}
	rows, err := k.finderRows(ctx, fmt.Sprintf("SELECT sum(baseline), sum(value), count(*) FROM %s WHERE %s LIMIT 1", table, where))
	if err != nil {
		return Outcome{}, err
	}
	v, err := numbers(rows, 3)
	if err != nil || v[2] == 0 {
		return Outcome{}, cannotf("the forecast finder has no judged output for this read")
	}
	n := int64(v[2])
	return Outcome{Measure: "forecast:" + f.Measure, Grain: FinderForecast, Filter: filterKey(f.Filters), Words: "forecast " + f.Measure,
		FirstAt: "the same week last time", LastAt: "the forecast", First: v[0], Last: v[1], FirstRows: n, LastRows: n}, nil
}

// readGroup compares one group's centre number with the size-weighted centre of the other groups.
func (k *Checker) readGroup(ctx context.Context, table, where string, f *FinderRead) (Outcome, error) {
	id := ""
	for _, x := range f.Filters {
		if x.Column == "group_id" {
			id = fmt.Sprint(x.Value)
		}
	}
	if id == "" || !ident.MatchString(f.Measure) {
		return Outcome{}, cannotf("a group read needs a group_id filter and a centre measure")
	}
	where = strings.Replace(where, fmt.Sprintf(" AND CAST(group_id AS varchar) = %s", lit(id)), "", 1)
	rows, err := k.finderRows(ctx, fmt.Sprintf("SELECT CAST(group_id AS varchar), size, centre FROM %s WHERE %s AND row_kind = 'group' LIMIT 100", table, where))
	if err != nil {
		return Outcome{}, err
	}
	o := Outcome{Measure: "centre:" + f.Measure, Grain: FinderSegments, Filter: filterKey(f.Filters), Words: f.Measure,
		FirstAt: "the other groups", LastAt: "group " + id}
	var others float64
	for _, r := range rows {
		size, centre, ok := groupRow(r, f.Measure)
		switch {
		case !ok:
			continue
		case r[0] == id:
			o.Last, o.LastRows = centre, size
		default:
			others, o.FirstRows = others+centre*float64(size), o.FirstRows+size
		}
	}
	if o.LastRows == 0 || o.FirstRows == 0 {
		return Outcome{}, cannotf("the segments finder has no judged group %s with %s", id, f.Measure)
	}
	o.First = others / float64(o.FirstRows)
	return o, nil
}

func groupRow(r []string, measure string) (size int64, centre float64, ok bool) {
	if len(r) < 3 {
		return 0, 0, false
	}
	var c map[string]float64
	size, err := strconv.ParseInt(r[1], 10, 64)
	if err != nil || json.Unmarshal([]byte(r[2]), &c) != nil {
		return 0, 0, false
	}
	centre, ok = c[measure]
	return size, centre, ok
}

// readFlags compares the label share among flagged entities with the label share among all of them.
func (k *Checker) readFlags(ctx context.Context, table, where string, f *FinderRead) (Outcome, error) {
	rows, err := k.finderRows(ctx, fmt.Sprintf("SELECT overall_share, label_share, eligible, flagged FROM %s WHERE %s AND row_kind = 'entity_summary' LIMIT 1", table, where))
	if err != nil {
		return Outcome{}, err
	}
	v, err := numbers(rows, 4)
	if err != nil {
		return Outcome{}, cannotf("the anomaly finder has no judged label check for this read")
	}
	return Outcome{Measure: "label_share", Grain: FinderAnomaly, Filter: filterKey(f.Filters), Words: "label share",
		FirstAt: "all entities", LastAt: "flagged entities", First: v[0], Last: v[1], FirstRows: int64(v[2]), LastRows: int64(v[3])}, nil
}

// readPart reads one part of the latest judged change split: First is the size of the total change and Last that
// size plus the part, so the change is the part's share of the total, with its sign.
func (k *Checker) readPart(ctx context.Context, table, where string, f *FinderRead) (Outcome, error) {
	q := fmt.Sprintf("SELECT p.part, c.before, c.after FROM %[1]s p JOIN %[1]s c ON c._dataset_version = p._dataset_version AND c.row_kind = 'change' "+
		"AND c.measure = p.measure AND c.grain = p.grain AND c.at = p.at WHERE p.row_kind IN ('count_part', 'mix', 'rate') AND %[2]s ORDER BY p.at DESC LIMIT 1",
		table, where)
	rows, err := k.finderRows(ctx, q)
	if err != nil {
		return Outcome{}, err
	}
	v, err := numbers(rows, 3)
	if err != nil || v[2] == v[1] {
		return Outcome{}, cannotf("the change finder has no judged part for this read")
	}
	total := math.Abs(v[2] - v[1])
	return Outcome{Measure: "part:" + f.Measure, Grain: FinderChanges, Filter: filterKey(f.Filters), Words: "share of the change",
		FirstAt: "the total change", LastAt: "the part", First: total, Last: total + v[0], FirstRows: cube.MinCellRows, LastRows: cube.MinCellRows}, nil
}

func (k *Checker) finderRows(ctx context.Context, sqlText string) ([][]string, error) {
	return k.runSQL(ctx, sqlText, false, 0)
}

func numbers(rows [][]string, n int) ([]float64, error) {
	if len(rows) == 0 || len(rows[0]) < n {
		return nil, fmt.Errorf("no row")
	}
	out := make([]float64, n)
	for i := range out {
		v, err := strconv.ParseFloat(rows[0][i], 64)
		if err != nil {
			return nil, fmt.Errorf("column %d: %w", i, err)
		}
		out[i] = v
	}
	return out, nil
}

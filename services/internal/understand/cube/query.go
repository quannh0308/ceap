package cube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// Cells are rows of one cube grain, read into named numbers: keys first, then the measures the query asked for.
type Cells struct {
	Keys   []string
	Values []string
	Rows   []Cell
	SQL    string
	Where  string
}

// Cell is one cube row: its key values and its numbers by name.
type Cell struct {
	Key []string
	N   map[string]float64
}

// lit is a string literal for Athena.
func lit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// Value is one number a cube query reads, as its SQL expression and its name.
type Value struct{ Name, SQL string }

func col(name string) Value { return Value{name, "sum(" + name + ")"} }

func mapValue(m, key, name string) Value {
	return Value{name, fmt.Sprintf("sum(coalesce(element_at(%s, %s), 0))", m, lit(key))}
}

// where selects one grain of one version of the cube.
func where(p Plan, grain string) string {
	return fmt.Sprintf("_dataset_version = %d AND grain = %s", p.Version, lit(grain))
}

// grainSQL sums the values of one grain by its keys; parts of an append dataset add up.
func grainSQL(p Plan, grain string, keys []string, values []Value) (sqlText, filter string) {
	sel := append([]string{}, keys...)
	for _, v := range values {
		sel = append(sel, v.SQL+" AS "+`"`+v.Name+`"`)
	}
	filter = where(p, grain)
	sqlText = fmt.Sprintf(`SELECT %s FROM %q WHERE %s`, strings.Join(sel, ", "), Table(p.Dataset), filter)
	if len(keys) > 0 {
		sqlText += " GROUP BY " + strings.Join(keys, ", ") + " ORDER BY " + strings.Join(keys, ", ")
	}
	return sqlText, filter
}

// readGrain runs one grain query and reads its rows.
func readGrain(ctx context.Context, q readout.QueryRunner, p Plan, grain string, keys []string, values []Value) (Cells, error) {
	sqlText, filter := grainSQL(p, grain, keys, values)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return Cells{}, fmt.Errorf("read the %s cells of %s: %w", grain, p.Dataset, err)
	}
	out := Cells{Keys: keys, SQL: sqlText, Where: filter}
	for _, v := range values {
		out.Values = append(out.Values, v.Name)
	}
	for _, r := range rows {
		if len(r) < len(keys)+len(values) {
			continue
		}
		c := Cell{Key: r[:len(keys)], N: map[string]float64{}}
		for i, v := range values {
			c.N[v.Name], _ = strconv.ParseFloat(r[len(keys)+i], 64)
		}
		out.Rows = append(out.Rows, c)
	}
	return out, nil
}

// Centroids are the merged digest of one measure.
type Centroids []Centroid

// Centroid is one t-digest centroid: its mean and its weight.
type Centroid struct{ M, W float64 }

// digestSQL unnests the centroids of every measure of one grain; merging them is summing weights at a mean.
func digestSQL(p Plan, grain string) string {
	return fmt.Sprintf(`SELECT d.k, c.x.m, sum(c.x.w) FROM %q CROSS JOIN UNNEST(digests) AS d(k, arr) CROSS JOIN UNNEST(d.arr) AS c(x) WHERE %s GROUP BY 1, 2`,
		Table(p.Dataset), where(p, grain))
}

func readDigests(ctx context.Context, q readout.QueryRunner, p Plan, grain string) (digests map[string]Centroids, sqlText string, err error) {
	sqlText = digestSQL(p, grain)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, sqlText, fmt.Errorf("read the digests of %s: %w", p.Dataset, err)
	}
	out := map[string]Centroids{}
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		m, err1 := strconv.ParseFloat(r[1], 64)
		w, err2 := strconv.ParseFloat(r[2], 64)
		if err1 == nil && err2 == nil && w > 0 {
			out[r[0]] = append(out[r[0]], Centroid{m, w})
		}
	}
	return out, sqlText, nil
}

// Quantile reads one quantile from merged centroids by their cumulative weight, each centroid at the middle of its
// weight, as the cube job writes them.
func (cs Centroids) Quantile(q float64) (float64, bool) {
	points := sortCentroids(cs)
	var total float64
	for _, c := range points {
		total += c.W
	}
	if len(points) == 0 || total <= 0 {
		return 0, false
	}
	target, seen := q*total, 0.0
	marks := make([][2]float64, 0, len(points))
	for _, c := range points {
		marks = append(marks, [2]float64{seen + c.W/2, c.M})
		seen += c.W
	}
	if target <= marks[0][0] {
		return marks[0][1], true
	}
	for i := 1; i < len(marks); i++ {
		if target <= marks[i][0] {
			c0, m0, c1, m1 := marks[i-1][0], marks[i-1][1], marks[i][0], marks[i][1]
			return m0 + (m1-m0)*(target-c0)/(c1-c0), true
		}
	}
	return marks[len(marks)-1][1], true
}

func sortCentroids(cs Centroids) Centroids {
	out := slices.Clone(cs)
	slices.SortFunc(out, func(a, b Centroid) int { return cmp.Compare(a.M, b.M) })
	return out
}

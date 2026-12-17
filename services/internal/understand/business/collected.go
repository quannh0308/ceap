package business

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	// MinEmptyShare is the empty share from which CEAP asks when a column started to be collected.
	MinEmptyShare = 0.01
	// MaxCollectedColumns caps the columns one count by month reads.
	MaxCollectedColumns = 20
	// MaxFullScanRows is the largest table counted by month in full when it has no 43c sample.
	MaxFullScanRows = 50_000_000
	// MinBeforeShare is the least share of rows dated before the start, and MinFilledAfter the least filled share
	// after it, for a column to read as not collected before a date; a sparse column fails the second.
	MinBeforeShare = 0.01
	MinFilledAfter = 0.5
)

// Collected is a column that is empty in every month before Since and filled after: not collected before Since.
type Collected struct {
	Dataset, Column, Since string
	// RowsBefore is the rows dated before Since, scaled from the sample to the table.
	RowsBefore int64
}

// CollectedSQL counts rows and filled values by month of the time column for the mostly empty columns of a table.
func CollectedSQL(t Table, from string) (sql string, cols []string) {
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Name != t.Time && t.Rows > 0 && float64(c.NullCount) >= MinEmptyShare*float64(t.Rows) && len(cols) < MaxCollectedColumns {
			cols = append(cols, c.Name)
		}
	}
	if t.Time == "" || len(cols) == 0 {
		return "", nil
	}
	month := fmt.Sprintf("date_trunc('month', try_cast(%s AS timestamp))", Quote(t.Time))
	counts := make([]string, 0, len(cols))
	for _, c := range cols {
		counts = append(counts, "count("+Quote(c)+")")
	}
	sql = fmt.Sprintf(`SELECT CAST(%s AS varchar), count(*), %s FROM %s a WHERE %s IS NOT NULL GROUP BY 1 ORDER BY 1`,
		month, strings.Join(counts, ", "), from, month)
	return sql, cols
}

func sampleOf(t Table) string {
	return fmt.Sprintf(`(SELECT * FROM "ds_%s__sample" WHERE _dataset_version = %d)`, t.Dataset, t.Version)
}

// FindCollected runs one gated count by month per table, on its 43c sample, else in full on a small table.
func FindCollected(ctx context.Context, q readout.QueryRunner, gate ProbeGate, g Group) ([]Collected, error) {
	var out []Collected
	for _, t := range g.Tables {
		found, err := collectedOf(ctx, q, gate, t)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

func collectedOf(ctx context.Context, q readout.QueryRunner, gate ProbeGate, t Table) ([]Collected, error) {
	sql, cols := CollectedSQL(t, sampleOf(t))
	if sql == "" {
		return nil, nil
	}
	usd := AthenaMinBytes / 1e12 * AthenaUSDPerTB * 2
	id, err := reserveProbes(ctx, gate, usd)
	if err != nil {
		return nil, fmt.Errorf("reserve the count by month of %s: %w", t.Dataset, err)
	}
	rows, err := q.RunQuery(ctx, sql, nil)
	if err != nil && t.Rows <= MaxFullScanRows {
		full, _ := CollectedSQL(t, Pin(t))
		rows, err = q.RunQuery(ctx, full, nil)
	}
	if serr := settleProbes(ctx, gate, id, usd); serr != nil {
		return nil, serr
	}
	if err != nil {
		return nil, nil
	}
	return readCollected(t, cols, rows), nil
}

func reserveProbes(ctx context.Context, gate ProbeGate, usd float64) (string, error) {
	if gate == nil {
		return "", nil
	}
	return gate.ReserveProbes(ctx, usd)
}

func settleProbes(ctx context.Context, gate ProbeGate, id string, usd float64) error {
	if gate == nil {
		return nil
	}
	return gate.SettleProbes(ctx, id, usd)
}

// readCollected finds, per column, the first month with a value when every month before it has none.
func readCollected(t Table, cols []string, rows []readout.Row) []Collected {
	var total int64
	months := make([][]int64, 0, len(rows))
	for _, r := range rows {
		v, err := parseInts(r[1:], len(cols)+1)
		if err != nil {
			return nil
		}
		months = append(months, v)
		total += v[0]
	}
	var out []Collected
	for j, col := range cols {
		i := slices.IndexFunc(months, func(m []int64) bool { return m[j+1] > 0 })
		if i <= 0 {
			continue
		}
		var before, after, filled int64
		for k, m := range months {
			if k < i {
				before += m[0]
			} else {
				after, filled = after+m[0], filled+m[j+1]
			}
		}
		if float64(before) >= MinBeforeShare*float64(total) && float64(filled) >= MinFilledAfter*float64(after) {
			out = append(out, Collected{Dataset: t.Dataset, Column: col, Since: firstDay(rows[i][0]), RowsBefore: before * t.Rows / total})
		}
	}
	return out
}

func firstDay(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

package cube

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

// CountReversals counts, for each money column of a table whose rows carry a void, refund or dispute code, the
// negative rows with that code and those with none, in one scan: the clean rules split only the fare and the tip,
// and a negative total that is a reversal is no error either. Keys are the columns in words, as the clean rules name
// them; a table with no code or no money column reads nothing.
func CountReversals(ctx context.Context, q readout.QueryRunner, t business.Table) (map[string][2]int64, error) {
	cols := clean.FindColumns(t.Columns, "", "")
	if q == nil || cols.Code == "" || len(cols.Money) == 0 {
		return nil, nil
	}
	codes := make([]string, 0, len(cols.CodeValues))
	for _, v := range cols.CodeValues {
		codes = append(codes, "'"+strings.ReplaceAll(v, "'", "''")+"'")
	}
	in := fmt.Sprintf("coalesce(CAST(%q AS varchar) IN (%s), false)", cols.Code, strings.Join(codes, ", "))
	parts := make([]string, 0, 2*len(cols.Money))
	for _, m := range cols.Money {
		parts = append(parts, fmt.Sprintf("count_if(%q < 0 AND %s)", m, in), fmt.Sprintf("count_if(%q < 0 AND NOT %s)", m, in))
	}
	rows, err := q.RunQuery(ctx, fmt.Sprintf("SELECT %s FROM %q WHERE _dataset_version = %d", strings.Join(parts, ", "), "ds_"+t.Dataset, t.Version), nil)
	if err != nil {
		return nil, fmt.Errorf("count the reversals of %s: %w", t.Dataset, err)
	}
	if len(rows) == 0 || len(rows[0]) < len(parts) {
		return nil, nil
	}
	out := map[string][2]int64{}
	for i, m := range cols.Money {
		reversed, _ := strconv.ParseInt(rows[0][2*i], 10, 64)
		noCode, _ := strconv.ParseInt(rows[0][2*i+1], 10, 64)
		out[strings.ReplaceAll(m, "_", " ")] = [2]int64{reversed, noCode}
	}
	return out, nil
}

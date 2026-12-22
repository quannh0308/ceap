package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// lakeLines runs the brief self-check's source queries with the readout's query runner.
type lakeLines struct{ q readout.QueryRunner }

func (l lakeLines) RunQuery(ctx context.Context, sql string) ([][]string, error) {
	rows, err := l.q.RunQuery(ctx, sql, nil)
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out, err
}

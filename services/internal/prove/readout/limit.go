package readout

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

// MaxRows is the most data rows any API or MCP answer may hold.
const MaxRows = athenarun.MaxRows

var ErrNoLimit = athenarun.ErrNoLimit

// CheckRowLimit refuses SQL whose last clause is not a LIMIT of at most that many rows.
func CheckRowLimit(sql string, most int) error { return athenarun.CheckRowLimit(sql, most) }

// RunRows runs a query that returns data rows, and refuses it unless it ends in a LIMIT of at most that many rows.
func (r *AthenaRunner) RunRows(ctx context.Context, sql string, params []string, most int) ([]Row, error) {
	if err := CheckRowLimit(sql, most); err != nil {
		return nil, err
	}
	return r.RunQuery(ctx, sql, params)
}

// RunMeasured runs a query and says which Athena query ran it and how many bytes it scanned.
func (r *AthenaRunner) RunMeasured(ctx context.Context, sql string, params []string) (rows []Row, queryID string, scanned int64, err error) {
	return r.run(ctx, sql, params)
}

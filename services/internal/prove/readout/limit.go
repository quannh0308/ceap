package readout

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
)

// MaxRows is the most data rows any API or MCP answer may hold.
const MaxRows = 100

var (
	ErrNoLimit = errors.New("a query that returns rows needs a LIMIT")
	finalLimit = regexp.MustCompile(`(?is)\blimit\s+(\d+)\s*(?:offset\s+\d+\s*)?;?\s*$`)
)

// CheckRowLimit refuses SQL whose last clause is not a LIMIT of at most that many rows.
func CheckRowLimit(sql string, most int) error {
	if most <= 0 || most > MaxRows {
		most = MaxRows
	}
	m := finalLimit.FindStringSubmatch(sql)
	if m == nil {
		return fmt.Errorf("%w of at most %d", ErrNoLimit, most)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n > most {
		return fmt.Errorf("%w of at most %d, not %s", ErrNoLimit, most, m[1])
	}
	return nil
}

// RunRows runs a query that returns data rows, and refuses it unless it ends in a LIMIT of at most that many rows.
func (r *AthenaRunner) RunRows(ctx context.Context, sql string, params []string, most int) ([]Row, error) {
	if err := CheckRowLimit(sql, most); err != nil {
		return nil, err
	}
	return r.RunQuery(ctx, sql, params)
}

// RunMeasured runs a query and says which Athena query ran it and how many bytes it scanned.
func (r *AthenaRunner) RunMeasured(ctx context.Context, sql string, params []string) (rows []Row, queryID string, scanned int64, err error) {
	rows, queryID, err = r.runQuery(ctx, sql, params)
	if queryID == "" {
		return rows, queryID, 0, err
	}
	out, statErr := r.client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(queryID)})
	if statErr == nil && out.QueryExecution.Statistics != nil {
		scanned = aws.ToInt64(out.QueryExecution.Statistics.DataScannedInBytes)
	}
	return rows, queryID, scanned, err
}

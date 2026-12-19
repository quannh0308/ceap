// Package athenarun is the one place CEAP starts an Athena query: it starts it, waits for it and reads its rows.
// A test fails when any other file in services/ calls StartQueryExecution.
package athenarun

import (
	"context"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

var (
	ErrFailed  = errors.New("query failed")
	ErrPending = errors.New("query still running")
)

// ScanRecorder adds a finished query's billed bytes to the cost ledger; the family comes from the context.
type ScanRecorder interface {
	RecordScan(ctx context.Context, billed int64)
}

type recorderBox struct{ r ScanRecorder }

var scans atomic.Pointer[recorderBox]

// SetScanRecorder names the cost ledger every query of this process reports to; each command sets it once at start.
func SetScanRecorder(r ScanRecorder) {
	scans.Store(&recorderBox{r: r})
}

// recordScan reports a query that Athena bills: a succeeded or cancelled one, at least the 10 MB Athena bills.
func recordScan(ctx context.Context, state types.QueryExecutionState, stats *types.QueryExecutionStatistics) {
	box := scans.Load()
	if box == nil || box.r == nil || (state != types.QueryExecutionStateSucceeded && state != types.QueryExecutionStateCancelled) {
		return
	}
	var scanned int64
	if stats != nil {
		scanned = aws.ToInt64(stats.DataScannedInBytes)
	}
	box.r.RecordScan(ctx, max(scanned, prices.AthenaMinScanBytes))
}

type API interface {
	StartQueryExecution(ctx context.Context, in *athena.StartQueryExecutionInput, opts ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error)
	GetQueryExecution(ctx context.Context, in *athena.GetQueryExecutionInput, opts ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error)
	GetQueryResults(ctx context.Context, in *athena.GetQueryResultsInput, opts ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error)
}

// Query is one statement and where it runs.
type Query struct {
	SQL       string
	Params    []string
	Workgroup string
	Catalog   string
	Database  string
	Results   *types.ResultConfiguration
}

// Result is a finished query: its id, the bytes it scanned, and every row with the header row first.
type Result struct {
	ID      string
	Scanned int64
	Rows    []types.Row
}

// Runner polls every Poll for at most Polls times.
type Runner struct {
	Client API
	Sleep  func(context.Context, time.Duration) error
	Poll   time.Duration
	Polls  int
}

func (r Runner) Run(ctx context.Context, q Query) (Result, error) {
	id, err := r.Start(ctx, q)
	if err != nil {
		return Result{}, err
	}
	res := Result{ID: id}
	if res.Scanned, err = r.wait(ctx, res.ID); err != nil {
		return res, err
	}
	res.Rows, err = r.collect(ctx, res.ID)
	return res, err
}

func optional(v string) *string {
	if v == "" {
		return nil
	}
	return aws.String(v)
}

func (r Runner) wait(ctx context.Context, id string) (int64, error) {
	for range r.Polls {
		out, err := r.Client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(id)})
		if err != nil {
			return 0, fmt.Errorf("query %s: %w: %w", id, ErrFailed, err)
		}
		q := out.QueryExecution
		recordScan(ctx, q.Status.State, q.Statistics)
		switch q.Status.State {
		case types.QueryExecutionStateSucceeded:
			if q.Statistics == nil {
				return 0, nil
			}
			return aws.ToInt64(q.Statistics.DataScannedInBytes), nil
		case types.QueryExecutionStateFailed, types.QueryExecutionStateCancelled:
			return 0, fmt.Errorf("query %s %s: %s: %w", id, q.Status.State, aws.ToString(q.Status.StateChangeReason), ErrFailed)
		}
		if err := r.Sleep(ctx, r.Poll); err != nil {
			return 0, fmt.Errorf("query %s: %w: %w", id, ErrFailed, err)
		}
	}
	return 0, fmt.Errorf("query %s still running after %s: %w", id, time.Duration(r.Polls)*r.Poll, ErrPending)
}

func (r Runner) collect(ctx context.Context, id string) ([]types.Row, error) {
	var rows []types.Row
	var token *string
	for {
		out, err := r.Client.GetQueryResults(ctx, &athena.GetQueryResultsInput{QueryExecutionId: aws.String(id), NextToken: token})
		if err != nil {
			return nil, fmt.Errorf("query %s results: %w: %w", id, ErrFailed, err)
		}
		rows = append(rows, out.ResultSet.Rows...)
		if token = out.NextToken; token == nil {
			return rows, nil
		}
	}
}

// Strings turns rows into their text cells, without the header row.
func Strings(rows []types.Row) [][]string {
	out := make([][]string, 0, max(len(rows)-1, 0))
	for _, row := range rows[min(1, len(rows)):] {
		cells := make([]string, len(row.Data))
		for i, d := range row.Data {
			cells[i] = aws.ToString(d.VarCharValue)
		}
		out = append(out, cells)
	}
	return out
}

// Start starts a query and returns its id without waiting, for a run that a later read finishes.
func (r Runner) Start(ctx context.Context, q Query) (string, error) {
	in := &athena.StartQueryExecutionInput{QueryString: aws.String(q.SQL), WorkGroup: aws.String(q.Workgroup), ExecutionParameters: q.Params, ResultConfiguration: q.Results}
	if q.Catalog != "" || q.Database != "" {
		in.QueryExecutionContext = &types.QueryExecutionContext{Catalog: optional(q.Catalog), Database: optional(q.Database)}
	}
	out, err := r.Client.StartQueryExecution(ctx, in)
	if err != nil {
		return "", fmt.Errorf("start: %w: %w", ErrFailed, err)
	}
	return aws.ToString(out.QueryExecutionId), nil
}

// Read reads a started query once: done is false while it runs, and a finished query returns its rows.
func (r Runner) Read(ctx context.Context, id string) (res Result, done bool, err error) {
	out, err := r.Client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(id)})
	if err != nil {
		return Result{}, false, fmt.Errorf("query %s: %w: %w", id, ErrFailed, err)
	}
	q := out.QueryExecution
	recordScan(ctx, q.Status.State, q.Statistics)
	switch q.Status.State {
	case types.QueryExecutionStateSucceeded:
	case types.QueryExecutionStateFailed, types.QueryExecutionStateCancelled:
		return Result{}, true, fmt.Errorf("query %s %s: %s: %w", id, q.Status.State, aws.ToString(q.Status.StateChangeReason), ErrFailed)
	default:
		return Result{}, false, nil
	}
	res = Result{ID: id}
	if q.Statistics != nil {
		res.Scanned = aws.ToInt64(q.Statistics.DataScannedInBytes)
	}
	res.Rows, err = r.collect(ctx, id)
	return res, true, err
}

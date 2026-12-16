package readout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

const (
	QueryLimit = 25 * time.Second
	pollEvery  = 500 * time.Millisecond
	database   = "ceap"
)

var (
	ErrPending     = errors.New("readout_pending")
	ErrQueryFailed = errors.New("readout query failed")
)

type AthenaRunner struct {
	client             chooser.AthenaAPI
	workgroup, catalog string
	sleep              func(context.Context, time.Duration) error
	wait               time.Duration
}

func NewAthenaRunner(client chooser.AthenaAPI, workgroup, catalog string, sleep func(context.Context, time.Duration) error) *AthenaRunner {
	return &AthenaRunner{client: client, workgroup: workgroup, catalog: catalog, sleep: sleep, wait: QueryLimit}
}

// WithWait is the same runner waiting up to d for a query, for the heavy query runner.
func (r *AthenaRunner) WithWait(d time.Duration) *AthenaRunner {
	next := *r
	next.wait = d
	return &next
}

func (r *AthenaRunner) RunQuery(ctx context.Context, sql string, params []string) ([]Row, error) {
	rows, _, err := r.runQuery(ctx, sql, params)
	return rows, err
}

// RunQueryID runs a query and also says which Athena query ran it, for the pin of its result.
func (r *AthenaRunner) RunQueryID(ctx context.Context, sql string) (rows [][]string, queryID string, err error) {
	found, id, err := r.runQuery(ctx, sql, nil)
	for _, row := range found {
		rows = append(rows, row)
	}
	return rows, id, err
}

func (r *AthenaRunner) runQuery(ctx context.Context, sql string, params []string) ([]Row, string, error) {
	start, err := r.client.StartQueryExecution(ctx, &athena.StartQueryExecutionInput{
		QueryString: aws.String(sql), WorkGroup: aws.String(r.workgroup), ExecutionParameters: params,
		QueryExecutionContext: &types.QueryExecutionContext{Catalog: aws.String(r.catalog), Database: aws.String(database)},
	})
	if err != nil {
		return nil, "", fmt.Errorf("start readout query: %w: %w", ErrQueryFailed, err)
	}
	id := aws.ToString(start.QueryExecutionId)
	if err := r.waitForQuery(ctx, id); err != nil {
		return nil, id, err
	}
	rows, err := r.collectRows(ctx, id)
	return rows, id, err
}

func (r *AthenaRunner) waitForQuery(ctx context.Context, id string) error {
	for range int(r.wait / pollEvery) {
		out, err := r.client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(id)})
		if err != nil {
			return fmt.Errorf("readout query %s: %w: %w", id, ErrQueryFailed, err)
		}
		switch q := out.QueryExecution; q.Status.State {
		case types.QueryExecutionStateSucceeded:
			return nil
		case types.QueryExecutionStateFailed, types.QueryExecutionStateCancelled:
			return fmt.Errorf("readout query %s %s: %s: %w", id, q.Status.State, aws.ToString(q.Status.StateChangeReason), ErrQueryFailed)
		}
		if err := r.sleep(ctx, pollEvery); err != nil {
			return fmt.Errorf("readout query %s: %w: %w", id, ErrQueryFailed, err)
		}
	}
	return fmt.Errorf("readout query %s still running after %s: %w", id, r.wait, ErrPending)
}

func (r *AthenaRunner) collectRows(ctx context.Context, id string) ([]Row, error) {
	var rows []Row
	var token *string
	for header := true; ; header = false {
		out, err := r.client.GetQueryResults(ctx, &athena.GetQueryResultsInput{QueryExecutionId: aws.String(id), NextToken: token})
		if err != nil {
			return nil, fmt.Errorf("readout query %s results: %w: %w", id, ErrQueryFailed, err)
		}
		page := out.ResultSet.Rows
		if header && len(page) > 0 {
			page = page[1:]
		}
		for _, row := range page {
			cells := make(Row, len(row.Data))
			for i, d := range row.Data {
				cells[i] = aws.ToString(d.VarCharValue)
			}
			rows = append(rows, cells)
		}
		if token = out.NextToken; token == nil {
			return rows, nil
		}
	}
}

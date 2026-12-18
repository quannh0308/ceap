package readout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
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

// RunQueryScanned runs a query and also says how many bytes Athena scanned for it.
func (r *AthenaRunner) RunQueryScanned(ctx context.Context, sql string) ([]Row, int64, error) {
	rows, _, scanned, err := r.run(ctx, sql, nil)
	return rows, scanned, err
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
	rows, id, _, err := r.run(ctx, sql, params)
	return rows, id, err
}

func (r *AthenaRunner) run(ctx context.Context, sql string, params []string) (rows []Row, queryID string, scanned int64, err error) {
	runner := athenarun.Runner{Client: r.client, Sleep: r.sleep, Poll: pollEvery, Polls: int(r.wait / pollEvery)}
	res, err := runner.Run(ctx, athenarun.Query{SQL: sql, Params: params, Workgroup: r.workgroup, Catalog: r.catalog, Database: database})
	switch {
	case errors.Is(err, athenarun.ErrPending):
		return nil, res.ID, 0, fmt.Errorf("readout query %s: %w: %w", res.ID, ErrPending, err)
	case err != nil:
		return nil, res.ID, 0, fmt.Errorf("readout query %s: %w: %w", res.ID, ErrQueryFailed, err)
	}
	rows = make([]Row, 0, len(res.Rows))
	for _, cells := range athenarun.Strings(res.Rows) {
		rows = append(rows, cells)
	}
	return rows, res.ID, res.Scanned, nil
}

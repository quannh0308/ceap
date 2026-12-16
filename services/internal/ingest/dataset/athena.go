package dataset

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
)

const profileQuery = `SELECT column_name, data_type, row_count, null_count, non_null_count, distinct_count,
  min_value, max_value, mean, json_format(CAST(top_values AS JSON)) AS top_values,
  histogram, rows_per_day
FROM "%s"."ceap"."profiles"
WHERE dataset_id = ? AND dataset_version = ?
ORDER BY ordinal`

const (
	pollInterval = 250 * time.Millisecond
	maxPolls     = 100
	profileWidth = 12
	profileTTL   = 10 * time.Minute
)

type AthenaAPI interface {
	StartQueryExecution(ctx context.Context, in *athena.StartQueryExecutionInput, opts ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error)
	GetQueryExecution(ctx context.Context, in *athena.GetQueryExecutionInput, opts ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error)
	GetQueryResults(ctx context.Context, in *athena.GetQueryResultsInput, opts ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error)
}

type AthenaProfileReader struct {
	client    AthenaAPI
	workgroup string
	catalog   string
	sleep     func(context.Context, time.Duration) error
	now       func() time.Time
	mu        sync.Mutex
	cache     map[string]cachedProfile
}

type cachedProfile struct {
	columns []ColumnProfile
	at      time.Time
}

func NewAthenaProfileReader(client AthenaAPI, workgroup, catalog string, sleep func(context.Context, time.Duration) error) *AthenaProfileReader {
	return &AthenaProfileReader{client: client, workgroup: workgroup, catalog: catalog, sleep: sleep, now: time.Now, cache: map[string]cachedProfile{}}
}

func SleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (r *AthenaProfileReader) ReadProfile(ctx context.Context, id string, version int) ([]ColumnProfile, error) {
	if err := ValidateDatasetID(id); err != nil {
		return nil, err
	}
	key := id + "@" + strconv.Itoa(version)
	if cols, ok := r.readCache(key); ok {
		return cols, nil
	}
	cols, err := r.queryProfile(ctx, id, version)
	if err == nil && len(cols) > 0 {
		r.mu.Lock()
		r.cache[key] = cachedProfile{columns: cols, at: r.now()}
		r.mu.Unlock()
	}
	return cols, err
}

func (r *AthenaProfileReader) readCache(key string) ([]ColumnProfile, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.cache[key]
	if !ok || r.now().Sub(c.at) > profileTTL {
		return nil, false
	}
	return c.columns, true
}

func (r *AthenaProfileReader) queryProfile(ctx context.Context, id string, version int) ([]ColumnProfile, error) {
	start, err := r.client.StartQueryExecution(ctx, &athena.StartQueryExecutionInput{
		QueryString:         aws.String(fmt.Sprintf(profileQuery, r.catalog)),
		WorkGroup:           aws.String(r.workgroup),
		ExecutionParameters: []string{"'" + id + "'", strconv.Itoa(version)},
	})
	if err != nil {
		return nil, fmt.Errorf("start profile query: %w: %w", ErrQueryFailed, err)
	}
	queryID := aws.ToString(start.QueryExecutionId)
	if err := r.waitForQuery(ctx, queryID); err != nil {
		return nil, err
	}
	return r.collectProfile(ctx, queryID)
}

func (r *AthenaProfileReader) waitForQuery(ctx context.Context, queryID string) error {
	for range maxPolls {
		out, err := r.client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(queryID)})
		if err != nil {
			return fmt.Errorf("profile query %s: %w: %w", queryID, ErrQueryFailed, err)
		}
		status := out.QueryExecution.Status
		switch status.State {
		case types.QueryExecutionStateSucceeded:
			return nil
		case types.QueryExecutionStateFailed, types.QueryExecutionStateCancelled:
			return fmt.Errorf("profile query %s %s: %s: %w", queryID, status.State, aws.ToString(status.StateChangeReason), ErrQueryFailed)
		}
		if err := r.sleep(ctx, pollInterval); err != nil {
			return fmt.Errorf("profile query %s: %w: %w", queryID, ErrQueryFailed, err)
		}
	}
	return fmt.Errorf("profile query %s did not finish in time: %w", queryID, ErrQueryFailed)
}

func (r *AthenaProfileReader) collectProfile(ctx context.Context, queryID string) ([]ColumnProfile, error) {
	rows, err := collectRows(ctx, r.client, queryID)
	if err != nil {
		return nil, err
	}
	columns := make([]ColumnProfile, 0, len(rows))
	for _, row := range rows[min(1, len(rows)):] {
		column, err := parseProfileRow(row)
		if err != nil {
			return nil, fmt.Errorf("profile query %s: %w: %w", queryID, ErrQueryFailed, err)
		}
		columns = append(columns, column)
	}
	return columns, nil
}

func collectRows(ctx context.Context, client AthenaAPI, queryID string) ([]types.Row, error) {
	var rows []types.Row
	var token *string
	for {
		out, err := client.GetQueryResults(ctx, &athena.GetQueryResultsInput{QueryExecutionId: aws.String(queryID), NextToken: token})
		if err != nil {
			return nil, fmt.Errorf("query %s results: %w: %w", queryID, ErrQueryFailed, err)
		}
		rows = append(rows, out.ResultSet.Rows...)
		if token = out.NextToken; token == nil {
			return rows, nil
		}
	}
}

func parseProfileRow(row types.Row) (ColumnProfile, error) {
	if len(row.Data) != profileWidth {
		return ColumnProfile{}, fmt.Errorf("row has %d fields, want %d", len(row.Data), profileWidth)
	}
	cell := func(i int) *string { return row.Data[i].VarCharValue }
	counts := make([]int64, 4)
	for i := range counts {
		n, err := strconv.ParseInt(aws.ToString(cell(2+i)), 10, 64)
		if err != nil {
			return ColumnProfile{}, fmt.Errorf("parse count: %w", err)
		}
		counts[i] = n
	}
	mean, err := parseMean(cell(8))
	if err != nil {
		return ColumnProfile{}, err
	}
	values, err := parseTopValues(cell(9))
	if err != nil {
		return ColumnProfile{}, err
	}
	column := ColumnProfile{
		Name: aws.ToString(cell(0)), Type: aws.ToString(cell(1)),
		RowCount: counts[0], NullCount: counts[1], NonNullCount: counts[2], DistinctCount: counts[3],
		Min: cell(6), Max: cell(7), Mean: mean, TopValues: values,
	}
	if err := parseCharts(&column, cell(10), cell(11)); err != nil {
		return ColumnProfile{}, err
	}
	return column, nil
}

func parseCharts(column *ColumnProfile, histogram, days *string) error {
	charts := &Charts{}
	if text := aws.ToString(histogram); text != "" {
		charts.Histogram = &Histogram{}
		if err := json.Unmarshal([]byte(text), charts.Histogram); err != nil {
			return fmt.Errorf("parse histogram: %w", err)
		}
	}
	if text := aws.ToString(days); text != "" {
		if err := json.Unmarshal([]byte(text), &charts.RowsPerDay); err != nil {
			return fmt.Errorf("parse rows per day: %w", err)
		}
	}
	if charts.Histogram != nil || len(charts.RowsPerDay) > 0 {
		column.Charts = charts
	}
	return nil
}

func parseTopValues(raw *string) ([]TopValue, error) {
	var top []struct {
		Value string `json:"value"`
		Count int64  `json:"count"`
	}
	if text := aws.ToString(raw); text != "" {
		if err := json.Unmarshal([]byte(text), &top); err != nil {
			return nil, fmt.Errorf("parse top values: %w", err)
		}
	}
	values := make([]TopValue, len(top))
	for i, t := range top {
		values[i] = TopValue(t)
	}
	return values, nil
}

func parseMean(raw *string) (*float64, error) {
	if raw == nil || *raw == "" {
		return nil, nil
	}
	mean, err := strconv.ParseFloat(*raw, 64)
	if err != nil {
		return nil, fmt.Errorf("parse mean: %w", err)
	}
	return &mean, nil
}

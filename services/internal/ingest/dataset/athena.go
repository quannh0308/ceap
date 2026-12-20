package dataset

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

const profileQuery = `SELECT column_name, data_type, row_count, null_count, non_null_count, distinct_count,
  min_value, max_value, mean, json_format(CAST(top_values AS JSON)) AS top_values,
  histogram, rows_per_day, estimate_note
FROM "%s"."ceap"."profiles"
WHERE dataset_id = ? AND dataset_version = ?
ORDER BY ordinal`

const (
	pollInterval = 250 * time.Millisecond
	maxPolls     = 100
	profileWidth = 13
	profileTTL   = 10 * time.Minute
	keptTTL      = time.Hour
	keptPrefix   = "profilecache#"
)

type ProfileKeep interface {
	GetBlob(ctx context.Context, pk, sk string) ([]byte, bool, error)
	PutBlob(ctx context.Context, pk, sk string, body []byte, now time.Time) error
}

type keptProfile struct {
	At      time.Time       `json:"at"`
	Columns []ColumnProfile `json:"columns"`
}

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
	Keep      ProfileKeep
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
	if cols, ok := r.readKept(ctx, key); ok {
		r.remember(key, cols)
		return cols, nil
	}
	cols, err := r.queryProfile(ctx, id, version)
	if err == nil && len(cols) > 0 {
		r.remember(key, cols)
		r.writeKept(ctx, key, cols)
	}
	return cols, err
}

func (r *AthenaProfileReader) remember(key string, cols []ColumnProfile) {
	r.mu.Lock()
	r.cache[key] = cachedProfile{columns: cols, at: r.now()}
	r.mu.Unlock()
}

func (r *AthenaProfileReader) readKept(ctx context.Context, key string) ([]ColumnProfile, bool) {
	if r.Keep == nil {
		return nil, false
	}
	body, found, err := r.Keep.GetBlob(ctx, keptPrefix+key, "latest")
	if err != nil || !found {
		return nil, false
	}
	var k keptProfile
	now := r.now()
	if json.Unmarshal(body, &k) != nil || len(k.Columns) == 0 || now.Sub(k.At) > keptTTL || k.At.After(now) {
		return nil, false
	}
	return k.Columns, true
}

func (r *AthenaProfileReader) writeKept(ctx context.Context, key string, cols []ColumnProfile) {
	if r.Keep == nil {
		return
	}
	now := r.now()
	body, err := json.Marshal(keptProfile{At: now, Columns: cols})
	if err != nil {
		return
	}
	if err := r.Keep.PutBlob(ctx, keptPrefix+key, "latest", body, now); err != nil {
		slog.WarnContext(ctx, "keeping a profile failed", "profile", key, "error", err)
	}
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
	queryID, rows, err := r.run(ctx, "profile", fmt.Sprintf(profileQuery, r.catalog), []string{"'" + id + "'", strconv.Itoa(version)})
	if err != nil {
		return nil, err
	}
	return collectProfile(queryID, rows)
}

// run sends one statement through the one Athena runner and keeps the header row first.
func (r *AthenaProfileReader) run(ctx context.Context, what, sql string, params []string) (string, []types.Row, error) {
	runner := athenarun.Runner{Client: r.client, Sleep: r.sleep, Poll: pollInterval, Polls: maxPolls}
	res, err := runner.Run(ctx, athenarun.Query{SQL: sql, Params: params, Workgroup: r.workgroup})
	if err != nil {
		return res.ID, nil, fmt.Errorf("%s query: %w: %w", what, ErrQueryFailed, err)
	}
	return res.ID, res.Rows, nil
}

func collectProfile(queryID string, rows []types.Row) ([]ColumnProfile, error) {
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
		Min: cell(6), Max: cell(7), Mean: mean, TopValues: values, EstimateNote: aws.ToString(cell(12)),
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

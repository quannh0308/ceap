package chooser

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"
)

const (
	gapFilter    = `program = ? AND run_day = CAST(? AS DATE) AND run_id = ?`
	countsQuery  = `SELECT 'all', count(*), count(DISTINCT subject) FROM %[1]s WHERE ` + gapFilter + ` UNION ALL SELECT excluded_reason, count(*), count(DISTINCT subject) FROM %[1]s WHERE ` + gapFilter + ` AND NOT eligible GROUP BY excluded_reason`
	eligibleSQL  = `SELECT gap_id, subject, field, coalesce(detail, ''), eligible, coalesce(cast(score AS varchar), '') FROM %s WHERE ` + gapFilter + ` AND eligible ORDER BY score DESC NULLS LAST, gap_id LIMIT %d`
	sampleSQL    = `SELECT gap_id, subject, field, coalesce(detail, ''), eligible FROM %s WHERE ` + gapFilter + ` ORDER BY gap_id LIMIT %d`
	allReasons   = "all"
	queryPoll    = time.Second
	maxQueryPoll = 240
)

var (
	ErrQueryFailed = errors.New("gap query failed")
	ulidPattern    = regexp.MustCompile(`^[0-9A-HJKMNP-TV-Z]{26}$`)
	programPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{2,39}$`)
	dayPattern     = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
)

type AthenaAPI interface {
	StartQueryExecution(ctx context.Context, in *athena.StartQueryExecutionInput, opts ...func(*athena.Options)) (*athena.StartQueryExecutionOutput, error)
	GetQueryExecution(ctx context.Context, in *athena.GetQueryExecutionInput, opts ...func(*athena.Options)) (*athena.GetQueryExecutionOutput, error)
	GetQueryResults(ctx context.Context, in *athena.GetQueryResultsInput, opts ...func(*athena.Options)) (*athena.GetQueryResultsOutput, error)
}

type AthenaGapReader struct {
	client    AthenaAPI
	workgroup string
	table     string
	results   *types.ResultConfiguration
	sleep     func(context.Context, time.Duration) error
}

// WithResults sends each query's results to its own place, encrypted with the given key. Only a workgroup that does
// not enforce its own result place accepts it.
func (r *AthenaGapReader) WithResults(location, kmsKey string) *AthenaGapReader {
	r.results = &types.ResultConfiguration{
		OutputLocation:          aws.String(location),
		EncryptionConfiguration: &types.EncryptionConfiguration{EncryptionOption: types.EncryptionOptionSseKms, KmsKey: aws.String(kmsKey)},
	}
	return r
}

func NewAthenaGapReader(client AthenaAPI, workgroup, catalog string, sleep func(context.Context, time.Duration) error) *AthenaGapReader {
	return &AthenaGapReader{client: client, workgroup: workgroup, table: `"` + catalog + `"."ceap"."gaps"`, sleep: sleep}
}

func buildGapParams(run RunRef) ([]string, error) {
	if !ulidPattern.MatchString(run.RunID) || !programPattern.MatchString(run.ProgramID) || !dayPattern.MatchString(run.RunDay) {
		return nil, fmt.Errorf("run %q of %q on %q: %w: bad run reference", run.RunID, run.ProgramID, run.RunDay, ErrQueryFailed)
	}
	return []string{"'" + run.ProgramID + "'", "'" + run.RunDay + "'", "'" + run.RunID + "'"}, nil
}

func (r *AthenaGapReader) ReadCounts(ctx context.Context, run RunRef) (Counts, int64, error) {
	params, err := buildGapParams(run)
	if err != nil {
		return Counts{}, 0, err
	}
	rows, scanned, err := r.runQuery(ctx, fmt.Sprintf(countsQuery, r.table), append(params, params...))
	if err != nil {
		return Counts{}, 0, err
	}
	counts := Counts{NotEligible: map[string]int{}}
	for _, row := range rows {
		if len(row) != 3 {
			return Counts{}, 0, fmt.Errorf("gap counts of run %s: %w: a row has %d fields", run.RunID, ErrQueryFailed, len(row))
		}
		n, err := strconv.Atoi(row[1])
		if err != nil {
			return Counts{}, 0, fmt.Errorf("gap counts of run %s: %w: %w", run.RunID, ErrQueryFailed, err)
		}
		if row[0] != allReasons {
			counts.NotEligible[row[0]] = n
			continue
		}
		counts.Gaps = n
		if counts.Subjects, err = strconv.Atoi(row[2]); err != nil {
			return Counts{}, 0, fmt.Errorf("gap counts of run %s: %w: %w", run.RunID, ErrQueryFailed, err)
		}
	}
	return counts, scanned, nil
}

func (r *AthenaGapReader) ReadEligibleGaps(ctx context.Context, run RunRef) ([]Gap, int64, error) {
	return r.readGaps(ctx, run, eligibleSQL, MaxEligibleGaps)
}

func (r *AthenaGapReader) ReadSample(ctx context.Context, run RunRef) ([]Gap, int64, error) {
	return r.readGaps(ctx, run, sampleSQL, MaxSampleGaps)
}

func (r *AthenaGapReader) readGaps(ctx context.Context, run RunRef, query string, limit int) ([]Gap, int64, error) {
	params, err := buildGapParams(run)
	if err != nil {
		return nil, 0, err
	}
	rows, scanned, err := r.runQuery(ctx, fmt.Sprintf(query, r.table, limit), params)
	if err != nil {
		return nil, 0, err
	}
	gaps := make([]Gap, len(rows))
	for i, row := range rows {
		g, err := parseGapRow(row)
		if err != nil {
			return nil, 0, fmt.Errorf("gaps of run %s: %w: %w", run.RunID, ErrQueryFailed, err)
		}
		gaps[i] = g
	}
	return gaps, scanned, nil
}

func parseGapRow(row []string) (Gap, error) {
	if len(row) != 5 && len(row) != 6 {
		return Gap{}, fmt.Errorf("a row has %d fields", len(row))
	}
	g := Gap{GapID: row[0], Subject: row[1], Field: row[2], Detail: row[3], Eligible: row[4] == "true"}
	if len(row) == 6 && row[5] != "" {
		score, err := strconv.ParseFloat(row[5], 64)
		if err != nil {
			return Gap{}, fmt.Errorf("score %q: %w", row[5], err)
		}
		g.Score = &score
	}
	return g, nil
}

func (r *AthenaGapReader) QueryRows(ctx context.Context, sql string, params []string) ([][]string, error) {
	rows, _, err := r.runQuery(ctx, sql, params)
	return rows, err
}

func (r *AthenaGapReader) runQuery(ctx context.Context, sql string, params []string) (rows [][]string, scanned int64, err error) {
	start, err := r.client.StartQueryExecution(ctx, &athena.StartQueryExecutionInput{
		QueryString: aws.String(sql), WorkGroup: aws.String(r.workgroup), ExecutionParameters: params, ResultConfiguration: r.results,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("start gap query: %w: %w", ErrQueryFailed, err)
	}
	id := aws.ToString(start.QueryExecutionId)
	if scanned, err = r.waitForQuery(ctx, id); err != nil {
		return nil, 0, err
	}
	rows, err = r.collectRows(ctx, id)
	return rows, scanned, err
}

func (r *AthenaGapReader) waitForQuery(ctx context.Context, id string) (int64, error) {
	for range maxQueryPoll {
		out, err := r.client.GetQueryExecution(ctx, &athena.GetQueryExecutionInput{QueryExecutionId: aws.String(id)})
		if err != nil {
			return 0, fmt.Errorf("gap query %s: %w: %w", id, ErrQueryFailed, err)
		}
		q := out.QueryExecution
		switch q.Status.State {
		case types.QueryExecutionStateSucceeded:
			return aws.ToInt64(q.Statistics.DataScannedInBytes), nil
		case types.QueryExecutionStateFailed, types.QueryExecutionStateCancelled:
			return 0, fmt.Errorf("gap query %s %s: %s: %w", id, q.Status.State, aws.ToString(q.Status.StateChangeReason), ErrQueryFailed)
		}
		if err := r.sleep(ctx, queryPoll); err != nil {
			return 0, fmt.Errorf("gap query %s: %w: %w", id, ErrQueryFailed, err)
		}
	}
	return 0, fmt.Errorf("gap query %s did not finish in time: %w", id, ErrQueryFailed)
}

func (r *AthenaGapReader) collectRows(ctx context.Context, id string) ([][]string, error) {
	var rows [][]string
	var token *string
	for header := true; ; header = false {
		out, err := r.client.GetQueryResults(ctx, &athena.GetQueryResultsInput{QueryExecutionId: aws.String(id), NextToken: token})
		if err != nil {
			return nil, fmt.Errorf("gap query %s results: %w: %w", id, ErrQueryFailed, err)
		}
		page := out.ResultSet.Rows
		if header && len(page) > 0 {
			page = page[1:]
		}
		for _, row := range page {
			cells := make([]string, len(row.Data))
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

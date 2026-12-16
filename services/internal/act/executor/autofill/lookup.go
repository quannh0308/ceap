package autofill

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	queryAttempts = 3
	lookupSQL     = `SELECT subject, norm, max_by(raw, n) AS top_raw, sum(n) AS cnt
FROM (SELECT CAST(%[1]s AS varchar) AS subject, CAST(%[2]s AS varchar) AS raw,
             lower(trim(regexp_replace(CAST(%[2]s AS varchar), '\s+', ' '))) AS norm, count(*) AS n
      FROM %[3]s
      WHERE _ingest_day <= CAST(? AS DATE) AND _dataset_version = ? AND trim(coalesce(CAST(%[2]s AS varchar), '')) <> ''
        AND CAST(%[1]s AS varchar) IN (SELECT subject FROM %[4]s
          WHERE program = ? AND run_day = CAST(? AS DATE) AND run_id = ? AND field = ? AND eligible)
      GROUP BY 1, 2, 3)
GROUP BY subject, norm`
)

var (
	ErrUnknownField   = errors.New("unknown_field")
	ErrEstimateFailed = errors.New("estimate_failed")
	columnPattern     = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,127}$`)
)

type Querier interface {
	QueryRows(ctx context.Context, sql string, params []string) ([][]string, error)
}

type Estimator struct {
	q        Querier
	profiles dataset.ProfileReader
	catalog  string

	minConfidence float64
	checks        []MaskedCheck
	fellThrough   int
}

func NewEstimator(q Querier, profiles dataset.ProfileReader, catalog string) *Estimator {
	return &Estimator{q: q, profiles: profiles, catalog: catalog}
}

func (e *Estimator) datasetTable(run chooser.RunRef) string {
	return quoteIdentifier(e.catalog) + `."ceap".` + quoteIdentifier("ds_"+run.DatasetID)
}

func (e *Estimator) gapsTable() string {
	return quoteIdentifier(e.catalog) + `."ceap"."gaps"`
}

func (e *Estimator) checkColumns(ctx context.Context, run chooser.RunRef, fields ...string) error {
	cols, err := e.profiles.ReadProfile(ctx, run.DatasetID, run.DatasetVersion)
	if err != nil {
		return fmt.Errorf("read columns of %s version %d: %w", run.DatasetID, run.DatasetVersion, err)
	}
	for _, f := range fields {
		known := slices.ContainsFunc(cols, func(c dataset.ColumnProfile) bool { return c.Name == f })
		if !known || !columnPattern.MatchString(f) {
			return fmt.Errorf("field %q of dataset %s: %w", f, run.DatasetID, ErrUnknownField)
		}
	}
	return nil
}

func quoteIdentifier(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

func quoteLiteral(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "''") + "'"
}

func (e *Estimator) queryRows(ctx context.Context, sql string, params []string) ([][]string, error) {
	var last error
	for range queryAttempts {
		rows, err := e.q.QueryRows(ctx, sql, params)
		if err == nil {
			return rows, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrEstimateFailed, err)
		}
		last = err
	}
	return nil, fmt.Errorf("query failed %d times: %w: %w", queryAttempts, ErrEstimateFailed, last)
}

func (e *Estimator) lookupCandidates(ctx context.Context, run chooser.RunRef, field string) (map[string]Candidate, error) {
	sql := fmt.Sprintf(lookupSQL, quoteIdentifier(run.SubjectColumn), quoteIdentifier(field), e.datasetTable(run), e.gapsTable())
	params := []string{
		quoteLiteral(run.RunDay), strconv.Itoa(run.DatasetVersion),
		quoteLiteral(run.ProgramID), quoteLiteral(run.RunDay), quoteLiteral(run.RunID), quoteLiteral(field),
	}
	rows, err := e.queryRows(ctx, sql, params)
	if err != nil {
		return nil, fmt.Errorf("look up %s of run %s: %w", field, run.RunID, err)
	}
	counts, err := groupValueCounts(rows)
	if err != nil {
		return nil, fmt.Errorf("look up %s of run %s: %w", field, run.RunID, err)
	}
	out := make(map[string]Candidate, len(counts))
	for subject, values := range counts {
		out[subject] = PickTop(subject, values)
	}
	return out, nil
}

func groupValueCounts(rows [][]string) (map[string][]ValueCount, error) {
	out := map[string][]ValueCount{}
	for _, row := range rows {
		if len(row) != 4 {
			return nil, fmt.Errorf("%w: a row has %d fields", ErrEstimateFailed, len(row))
		}
		n, err := strconv.Atoi(row[3])
		if err != nil {
			return nil, fmt.Errorf("%w: count %q: %w", ErrEstimateFailed, row[3], err)
		}
		out[row[0]] = append(out[row[0]], ValueCount{Norm: row[1], Raw: row[2], Count: n})
	}
	return out, nil
}

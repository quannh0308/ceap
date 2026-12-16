package enrich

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
	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

const (
	MaxRecordColumns = 12
	maxRecordValue   = 200
	queryAttempts    = 3
	gapRecordsSQL    = `SELECT * FROM (
  SELECT CAST(%[1]s AS varchar) AS subject, %[2]s,
         row_number() OVER (PARTITION BY CAST(%[1]s AS varchar)) AS rn
  FROM %[3]s
  WHERE _ingest_day <= CAST(? AS DATE) AND _dataset_version = ?
    AND CAST(%[1]s AS varchar) IN (SELECT subject FROM %[4]s
      WHERE program = ? AND run_day = CAST(? AS DATE) AND run_id = ? AND field = ? AND eligible)
) WHERE rn = 1`
	maskedRecordsSQL = `SELECT * FROM (
  SELECT CAST(%[1]s AS varchar) AS subject, %[2]s, CAST(%[5]s AS varchar) AS truth,
         row_number() OVER (PARTITION BY CAST(%[1]s AS varchar) ORDER BY xxhash64(to_utf8(CAST(%[5]s AS varchar)))) AS rn
  FROM %[3]s
  WHERE _ingest_day <= CAST(? AS DATE) AND _dataset_version = ? AND trim(coalesce(CAST(%[5]s AS varchar), '')) <> ''
) WHERE rn = 1 ORDER BY xxhash64(to_utf8(? || subject)), subject LIMIT %[4]d`
)

var (
	ErrUnknownField = errors.New("unknown_field")
	ErrQueryFailed  = errors.New("estimate_failed")
	columnPattern   = regexp.MustCompile(`^[a-z_][a-z0-9_]{0,127}$`)
)

type Querier interface {
	QueryRows(ctx context.Context, sql string, params []string) ([][]string, error)
}

// Record is one row of a subject, masked, as the app sees it; Truth is the known value a masked check hides.
type Record struct {
	Subject string
	Truth   string
	Fields  map[string]string
}

type table struct {
	catalog string
	run     chooser.RunRef
	columns []string
	pii     []string
}

func quoteIdentifier(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

func quoteLiteral(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }

func (t table) datasetTable() string {
	return quoteIdentifier(t.catalog) + `."ceap".` + quoteIdentifier("ds_"+t.run.DatasetID)
}

func (t table) gapsTable() string { return quoteIdentifier(t.catalog) + `."ceap"."gaps"` }

func pickColumns(cols []dataset.ColumnProfile, subject, field string) ([]string, error) {
	names := make([]string, 0, len(cols))
	for i := range cols {
		names = append(names, cols[i].Name)
	}
	if !slices.Contains(names, field) || !columnPattern.MatchString(field) || !columnPattern.MatchString(subject) {
		return nil, fmt.Errorf("field %q: %w", field, ErrUnknownField)
	}
	var out []string
	for _, n := range names {
		if n != field && columnPattern.MatchString(n) && !strings.HasPrefix(n, "_") && len(out) < MaxRecordColumns {
			out = append(out, n)
		}
	}
	return out, nil
}

func (t table) selectList() string {
	parts := make([]string, len(t.columns))
	for i, c := range t.columns {
		parts[i] = fmt.Sprintf("CAST(%s AS varchar) AS %s", quoteIdentifier(c), quoteIdentifier(c))
	}
	return strings.Join(parts, ", ")
}

func (t table) readGapRecords(ctx context.Context, q Querier, field string) (map[string]Record, error) {
	sql := fmt.Sprintf(gapRecordsSQL, quoteIdentifier(t.run.SubjectColumn), t.selectList(), t.datasetTable(), t.gapsTable())
	params := []string{
		quoteLiteral(t.run.RunDay), strconv.Itoa(t.run.DatasetVersion),
		quoteLiteral(t.run.ProgramID), quoteLiteral(t.run.RunDay), quoteLiteral(t.run.RunID), quoteLiteral(field),
	}
	rows, err := queryRows(ctx, q, sql, params)
	if err != nil {
		return nil, fmt.Errorf("read the records of run %s: %w", t.run.RunID, err)
	}
	out := make(map[string]Record, len(rows))
	for _, row := range rows {
		r := t.buildRecord(row, false)
		out[r.Subject] = r
	}
	return out, nil
}

func (t table) readMaskedRecords(ctx context.Context, q Querier, field string, n int) ([]Record, error) {
	sql := fmt.Sprintf(maskedRecordsSQL, quoteIdentifier(t.run.SubjectColumn), t.selectList(), t.datasetTable(), n, quoteIdentifier(field))
	seed := strings.Join([]string{t.run.ProgramID, field, t.run.RunDay}, "|")
	params := []string{quoteLiteral(t.run.RunDay), strconv.Itoa(t.run.DatasetVersion), quoteLiteral(seed)}
	rows, err := queryRows(ctx, q, sql, params)
	if err != nil {
		return nil, fmt.Errorf("read masked records of run %s: %w", t.run.RunID, err)
	}
	out := make([]Record, 0, len(rows))
	for _, row := range rows {
		out = append(out, t.buildRecord(row, true))
	}
	return out, nil
}

func (t table) buildRecord(row []string, withTruth bool) Record {
	get := func(i int) string {
		if i < len(row) {
			return llm.CleanText(row[i], maxRecordValue)
		}
		return ""
	}
	fields := make(map[string]string, len(t.columns))
	for i, c := range t.columns {
		fields[c] = get(i + 1)
	}
	r := Record{Subject: get(0), Fields: MaskRecord(fields, t.pii)}
	if withTruth {
		r.Truth = get(len(t.columns) + 1)
	}
	return r
}

func queryRows(ctx context.Context, q Querier, sql string, params []string) ([][]string, error) {
	var last error
	for range queryAttempts {
		rows, err := q.QueryRows(ctx, sql, params)
		if err == nil {
			return rows, nil
		}
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ErrQueryFailed, err)
		}
		last = err
	}
	return nil, fmt.Errorf("query failed %d times: %w: %w", queryAttempts, ErrQueryFailed, last)
}

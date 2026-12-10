package autofill

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/chooser"
)

const (
	MaxMasked         = 1000
	MinMaskedSample   = 50
	NoteBlocked       = "blocked_low_accuracy"
	partHidden        = "hidden"
	partCount         = "count"
	maskedFieldsInRow = 5
	maskedSQL         = `WITH present AS (
  SELECT CAST(%[1]s AS varchar) AS subject, CAST(%[2]s AS varchar) AS raw,
         lower(trim(regexp_replace(CAST(%[2]s AS varchar), '\s+', ' '))) AS norm
  FROM %[3]s
  WHERE _ingest_day <= CAST(? AS DATE) AND _dataset_version = ? AND trim(coalesce(CAST(%[2]s AS varchar), '')) <> ''
), keyed AS (
  SELECT subject, raw, norm, count(*) OVER (PARTITION BY subject) AS per_subject,
         xxhash64(to_utf8(? || chr(10) || subject || chr(10) || raw || chr(10)
           || CAST(row_number() OVER (PARTITION BY subject, raw) AS varchar))) AS h
  FROM present
), picked AS (
  SELECT subject, norm FROM keyed WHERE per_subject >= 2 ORDER BY h, subject, raw LIMIT %[4]d
)
SELECT 'hidden', subject, norm, '', 1 FROM picked
UNION ALL
SELECT 'count', subject, norm, max_by(raw, n), sum(n)
FROM (SELECT subject, raw, norm, count(*) AS n FROM present
      WHERE subject IN (SELECT subject FROM picked) GROUP BY 1, 2, 3)
GROUP BY subject, norm`
)

type MaskedCheck struct {
	Field                           string
	Masked, Filled, Correct         int
	Accuracy, Coverage              float64
	SmallSample, BlockedLowAccuracy bool
}

type HiddenValue struct {
	Subject, Norm string
}

func (e *Estimator) CheckMasked(ctx context.Context, run chooser.RunRef, field string, minConfidence float64) (MaskedCheck, error) {
	sql := fmt.Sprintf(maskedSQL, quoteIdentifier(run.SubjectColumn), quoteIdentifier(field), e.datasetTable(run), MaxMasked)
	seed := strings.Join([]string{run.ProgramID, field, run.RunDay}, "|")
	params := []string{quoteLiteral(run.RunDay), strconv.Itoa(run.DatasetVersion), quoteLiteral(seed)}
	rows, err := e.queryRows(ctx, sql, params)
	if err != nil {
		return MaskedCheck{}, fmt.Errorf("masked check of %s in run %s: %w", field, run.RunID, err)
	}
	hidden, counts, err := splitMaskedRows(rows)
	if err != nil {
		return MaskedCheck{}, fmt.Errorf("masked check of %s in run %s: %w", field, run.RunID, err)
	}
	return ScoreMasked(field, hidden, counts, minConfidence), nil
}

func splitMaskedRows(rows [][]string) ([]HiddenValue, map[string][]ValueCount, error) {
	var hidden []HiddenValue
	var countRows [][]string
	for _, row := range rows {
		if len(row) != maskedFieldsInRow {
			return nil, nil, fmt.Errorf("%w: a row has %d fields", ErrEstimateFailed, len(row))
		}
		switch row[0] {
		case partHidden:
			hidden = append(hidden, HiddenValue{Subject: row[1], Norm: row[2]})
		case partCount:
			countRows = append(countRows, row[1:])
		default:
			return nil, nil, fmt.Errorf("%w: unknown row part %q", ErrEstimateFailed, row[0])
		}
	}
	counts, err := groupValueCounts(countRows)
	return hidden, counts, err
}

func ScoreMasked(field string, hidden []HiddenValue, counts map[string][]ValueCount, minConfidence float64) MaskedCheck {
	c := MaskedCheck{Field: field, Masked: min(len(hidden), MaxMasked)}
	for _, h := range hidden[:c.Masked] {
		top := PickTop(h.Subject, removeOne(counts[h.Subject], h.Norm))
		if ScoreCandidate(top) < minConfidence {
			continue
		}
		c.Filled++
		if top.TopNorm == h.Norm {
			c.Correct++
		}
	}
	c.Accuracy = roundRatio(c.Correct, c.Filled)
	c.Coverage = roundRatio(c.Filled, c.Masked)
	c.SmallSample = c.Masked < MinMaskedSample
	c.BlockedLowAccuracy = !c.SmallSample && c.Accuracy < minConfidence
	return c
}

func removeOne(counts []ValueCount, norm string) []ValueCount {
	out := slices.Clone(counts)
	for i := range out {
		if out[i].Norm == norm {
			out[i].Count--
			break
		}
	}
	return out
}

func roundRatio(part, whole int) float64 {
	if whole == 0 {
		return 0
	}
	return math.Round(float64(part)/float64(whole)*scoreScale) / scoreScale
}

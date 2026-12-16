package dataset

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/athena/types"

	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
)

const (
	sampleQuery       = `SELECT * FROM "%s"."ceap"."ds_%s" TABLESAMPLE BERNOULLI(%s) WHERE _dataset_version = ? LIMIT %d`
	sampleTableQuery  = `SELECT * FROM "%s"."ceap"."ds_%s__sample" WHERE _dataset_version = ? LIMIT %d`
	tableBytesQuery   = `SELECT CAST(coalesce(sum(file_size_in_bytes), 0) AS varchar) FROM "%s"."ceap"."ds_%s$files"`
	fullReadMaxBytes  = 1 << 30
	sampleTargetRows  = 2000
	hiddenColumnStart = "_"
)

type AthenaRowSampler struct {
	reader *AthenaProfileReader
}

func NewAthenaRowSampler(client AthenaAPI, workgroup, catalog string, sleep func(context.Context, time.Duration) error) *AthenaRowSampler {
	return &AthenaRowSampler{reader: NewAthenaProfileReader(client, workgroup, catalog, sleep)}
}

func ChooseSamplePercent(rowCount int64) float64 {
	if rowCount <= 0 {
		return 100
	}
	return min(100, float64(sampleTargetRows)*100/float64(rowCount))
}

func (s *AthenaRowSampler) SampleRows(ctx context.Context, d Dataset, n int) (Sample, error) {
	if err := ValidateDatasetID(d.ID); err != nil {
		return Sample{}, err
	}
	version := []string{strconv.Itoa(d.Version)}
	sql := fmt.Sprintf(sampleTableQuery, s.reader.catalog, d.ID, n)
	if err := athenarun.CheckRowLimit(sql, n); err != nil {
		return Sample{}, err
	}
	_, rows, err := s.reader.run(ctx, "sample", sql, version)
	if err != nil {
		rows, err = s.readWhole(ctx, d, n)
	}
	if err != nil || len(rows) == 0 {
		return Sample{}, err
	}
	return convertSample(rows), nil
}

// readWhole samples the dataset table itself, for a version with no sample table, and only while the table is under
// 1 GiB, because a BERNOULLI sample reads every block.
func (s *AthenaRowSampler) readWhole(ctx context.Context, d Dataset, n int) ([]types.Row, error) {
	_, sized, err := s.reader.run(ctx, "table size", fmt.Sprintf(tableBytesQuery, s.reader.catalog, d.ID), nil)
	if err != nil {
		return nil, err
	}
	cells := athenarun.Strings(sized)
	if len(cells) == 0 || len(cells[0]) == 0 {
		return nil, fmt.Errorf("table size of %s: no row: %w", d.ID, ErrQueryFailed)
	}
	bytes, err := strconv.ParseInt(cells[0][0], 10, 64)
	if err != nil || bytes > fullReadMaxBytes {
		return nil, fmt.Errorf("%s has no sample table and is %s bytes, over the 1 GiB a full sample may read: %w", d.ID, cells[0][0], ErrQueryFailed)
	}
	pct := strconv.FormatFloat(ChooseSamplePercent(d.RowCount), 'f', 4, 64)
	_, rows, err := s.reader.run(ctx, "sample", fmt.Sprintf(sampleQuery, s.reader.catalog, d.ID, pct, n), []string{strconv.Itoa(d.Version)})
	return rows, err
}

func convertSample(rows []types.Row) Sample {
	var keep []int
	var sample Sample
	for i, d := range rows[0].Data {
		if name := aws.ToString(d.VarCharValue); !strings.HasPrefix(name, hiddenColumnStart) {
			keep = append(keep, i)
			sample.Columns = append(sample.Columns, name)
		}
	}
	for _, row := range rows[1:] {
		values := make([]string, len(keep))
		for j, i := range keep {
			if i < len(row.Data) {
				values[j] = aws.ToString(row.Data[i].VarCharValue)
			}
		}
		sample.Rows = append(sample.Rows, values)
	}
	return sample
}

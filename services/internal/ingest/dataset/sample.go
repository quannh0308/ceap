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
	pct := strconv.FormatFloat(ChooseSamplePercent(d.RowCount), 'f', 4, 64)
	sql := fmt.Sprintf(sampleQuery, s.reader.catalog, d.ID, pct, n)
	if err := athenarun.CheckRowLimit(sql, n); err != nil {
		return Sample{}, err
	}
	_, rows, err := s.reader.run(ctx, "sample", sql, []string{strconv.Itoa(d.Version)})
	if err != nil || len(rows) == 0 {
		return Sample{}, err
	}
	return convertSample(rows), nil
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

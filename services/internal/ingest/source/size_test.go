package source

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
)

type ranged map[string][]byte

func (r ranged) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	out := &s3.ListObjectsV2Output{}
	keys := make([]string, 0, len(r))
	for k := range r {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if strings.HasPrefix(k, aws.ToString(in.Prefix)) {
			out.Contents = append(out.Contents, types.Object{Key: aws.String(k), Size: aws.Int64(int64(len(r[k])))})
		}
	}
	return out, nil
}

func (r ranged) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	body, ok := r[aws.ToString(in.Key)]
	if !ok {
		return nil, errors.New("no such key")
	}
	var lo, hi int
	rng := strings.TrimPrefix(aws.ToString(in.Range), "bytes=")
	if n, err := fmt.Sscanf(rng, "-%d", &hi); err == nil && n == 1 {
		lo, hi = len(body)-hi, len(body)-1
	} else if _, err := fmt.Sscanf(rng, "%d-%d", &lo, &hi); err != nil {
		return nil, err
	}
	hi = min(hi, len(body)-1)
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body[lo : hi+1]))}, nil
}

func TestSizeVersionCountsParquetRowsFromFooters(t *testing.T) {
	file, err := os.ReadFile("testdata/rows1234.parquet")
	if err != nil {
		t.Fatal(err)
	}
	objects := ranged{"imports/tlc/1/data/a.parquet": file, "imports/tlc/1/data/b.parquet": file}
	rates := Rates{Parquet: 100, CSV: 10, Table: 50, TargetHours: 2, MaxWorkers: 10}
	got, err := SizeVersion(context.Background(), objects, "landing", DataPrefix("tlc", 1), "parquet", rates)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rows != 2468 || got.Objects != 2 || got.Bytes != int64(2*len(file)) || got.RowsFrom != "parquet footers" {
		t.Fatalf("sizing %+v", got)
	}
	if got.Ingest.Workers != 2 || got.IngestMinutes != 30 || got.Profile.Rows != 2468 {
		t.Fatalf("runs %+v", got)
	}
	if _, err := SizeVersion(context.Background(), ranged{"imports/x/1/data/a.parquet": []byte("not a parquet file")}, "landing", DataPrefix("x", 1), "parquet", rates); !errors.Is(err, ErrNotParquet) {
		t.Fatalf("bad footer %v", err)
	}
	if _, err := SizeVersion(context.Background(), ranged{}, "landing", DataPrefix("x", 1), "parquet", rates); !errors.Is(err, ErrNoObjects) {
		t.Fatalf("empty %v", err)
	}
}

func TestSizeVersionCountsCSVRowsFromASample(t *testing.T) {
	body := []byte("id,name\n" + strings.Repeat("1,abc\n", 999))
	objects := ranged{"uploads/w/1/w.csv": body}
	got, err := SizeVersion(context.Background(), objects, "landing", "uploads/w/1/w.csv", "csv", Rates{CSV: 1})
	if err != nil {
		t.Fatal(err)
	}
	if got.Rows != 1000 || got.Ingest.Rows != 1000 {
		t.Fatalf("sizing %+v", got)
	}
}

func TestTimeoutMinutesIsTwiceTheEstimateAndAtLeastHalfAnHour(t *testing.T) {
	for _, tc := range []struct {
		hours float64
		want  int
	}{{0.1, 30}, {1, 120}, {5.71, 686}} {
		got := TimeoutMinutes(estimateOf(tc.hours))
		if got != tc.want {
			t.Errorf("%v hours: %d minutes, want %d", tc.hours, got, tc.want)
		}
	}
}

func TestParquetRowsStopsOnAShortFooter(t *testing.T) {
	for _, footer := range [][]byte{{}, {0x15}, {0x00}, {0x1c, 0x15, 0x02}} {
		if _, err := ParquetRows(footer); !errors.Is(err, ErrNotParquet) {
			t.Errorf("%x: %v", footer, err)
		}
	}
}

func estimateOf(hours float64) estimate.Estimate { return estimate.Estimate{Hours: hours} }

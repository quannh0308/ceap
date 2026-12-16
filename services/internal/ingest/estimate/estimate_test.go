package estimate_test

import (
	"math"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-3 }

func TestAthenaBillsAtLeastTenMB(t *testing.T) {
	small := estimate.Athena(1000)
	if small.Bytes != estimate.AthenaMinBytes || !near(small.USD, 0.0001) {
		t.Fatalf("small query %+v", small)
	}
	if got := estimate.Athena(200 << 30); !near(got.USD, 1.0738) || len(got.Inputs) != 1 {
		t.Fatalf("200 GiB %+v", got)
	}
}

func TestGlueSizesWorkersFromRows(t *testing.T) {
	cases := []struct {
		rows    int64
		workers int
		hours   float64
	}{
		{rows: 10_000_000, workers: 2, hours: 10_000_000.0/(2*4900*3600) + 0.1},
		{rows: 100_000_000, workers: 3, hours: 100_000_000.0/(3*4900*3600) + 0.1},
		{rows: 1_000_000_000, workers: 10, hours: 1_000_000_000.0/(10*4900*3600) + 0.1},
	}
	for _, c := range cases {
		got := estimate.Glue(c.rows, estimate.Rates{})
		if got.Workers != c.workers || !near(got.Hours, c.hours) || !near(got.USD, float64(c.workers)*c.hours*0.44) || got.Kind != estimate.KindGlue {
			t.Fatalf("%d rows: %+v, want %d workers %.3f hours", c.rows, got, c.workers, c.hours)
		}
	}
	if got := estimate.Glue(1_000_000_000, estimate.Rates{RowsPerWorkerSecond: 49_000, TargetHours: 1, MaxWorkers: 40}); got.Workers != 6 {
		t.Fatalf("faster rate: %+v", got)
	}
}

func TestCSVRowsFromBytesAndASample(t *testing.T) {
	if got := estimate.CSVRows(10<<30, 1<<20, 8_000); got != 81_920_000 {
		t.Fatalf("rows %d", got)
	}
	if got := estimate.CSVRows(100, 0, 0); got != 0 {
		t.Fatalf("no sample %d", got)
	}
}

func TestMonthlyCountsStorageAndCompaction(t *testing.T) {
	if got := estimate.Monthly(5_000_000_000_000); !near(got, 157.5) {
		t.Fatalf("5 TB kept: %v", got)
	}
	e := estimate.Athena(0).WithMonthly(1_000_000_000)
	if !near(e.MonthlyUSD, 0.0315) || len(e.Inputs) != 2 {
		t.Fatalf("%+v", e)
	}
}

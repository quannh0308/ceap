// Package estimate prices a heavy job before it starts: an Athena query from the bytes it reads, a Glue job from the
// rows it reads, and the monthly cost of keeping a table. The rates are estimates until a measured run replaces them.
package estimate

import (
	"fmt"
	"math"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	KindAthena = "athena"
	KindGlue   = "glue"

	AthenaMinBytes          = 10 * 1000 * 1000
	usdPerTBScanned         = 5.0
	bytesPerTB              = 1e12
	bytesPerGB              = 1e9
	usdPerTableGBMonth      = 0.0265
	usdPerCompactedGB       = 0.005
	startHours              = 0.1
	minWorkers              = 2
	DefaultRowsPerWorkerSec = 4900
	DefaultTargetHours      = 2.0
	DefaultMaxWorkers       = 10
	glueWorkerType          = "G.1X"
)

// Rates are the stage's Glue sizing rules.
type Rates struct {
	RowsPerWorkerSecond float64
	TargetHours         float64
	MaxWorkers          int
}

// DefaultRates is the rate measured on the 10 million row CSV ingest: 10,000,000 rows in 1,016 s on 2 workers.
var DefaultRates = Rates{RowsPerWorkerSecond: DefaultRowsPerWorkerSec, TargetHours: DefaultTargetHours, MaxWorkers: DefaultMaxWorkers}

// Estimate is the cost of one job before it starts, with what it counts.
type Estimate struct {
	Kind       string   `json:"kind"`
	Rows       int64    `json:"rows,omitempty"`
	Bytes      int64    `json:"bytes,omitempty"`
	Workers    int      `json:"workers,omitempty"`
	Hours      float64  `json:"hours,omitempty"`
	USD        float64  `json:"usd"`
	MonthlyUSD float64  `json:"monthlyUsd,omitempty"`
	Inputs     []string `json:"inputs"`
}

// Athena prices a query that reads bytes, at least Athena's 10 MB minimum.
func Athena(bytes int64) Estimate {
	billed := max(bytes, AthenaMinBytes)
	return Estimate{Kind: KindAthena, Bytes: billed, USD: roundUp(float64(billed) / bytesPerTB * usdPerTBScanned),
		Inputs: []string{fmt.Sprintf("%d bytes read (at least 10 MB) at %.0f USD per TB scanned", billed, usdPerTBScanned)}}
}

// Glue sizes a job from its input rows: the workers that finish in the target hours, then the hours and the cost.
func Glue(rows int64, r Rates) Estimate {
	r = withDefaults(r)
	perWorker := r.RowsPerWorkerSecond * r.TargetHours * 3600
	workers := int(math.Ceil(float64(rows) / perWorker))
	workers = min(max(workers, minWorkers), max(r.MaxWorkers, minWorkers))
	hours := float64(rows)/(float64(workers)*r.RowsPerWorkerSecond*3600) + startHours
	usd := org.GlueRunUSD(glueWorkerType, workers, time.Duration(hours*float64(time.Hour)))
	return Estimate{Kind: KindGlue, Rows: rows, Workers: workers, Hours: roundUp(hours), USD: roundUp(usd), Inputs: []string{
		fmt.Sprintf("%d rows at %.0f rows per worker-second (estimate)", rows, r.RowsPerWorkerSecond),
		fmt.Sprintf("%d %s workers, %.1f hours to start", workers, glueWorkerType, startHours),
		fmt.Sprintf("%.2f USD per DPU-hour", org.USDPerDPUHour),
	}}
}

// CSVRows counts the rows of CSV objects from their bytes over the average row size of a sample.
func CSVRows(totalBytes, sampleBytes, sampleRows int64) int64 {
	if sampleRows <= 0 || sampleBytes <= 0 {
		return 0
	}
	return int64(math.Ceil(float64(totalBytes) * float64(sampleRows) / float64(sampleBytes)))
}

// Monthly is the ongoing cost of a table that keeps tableBytes over all its versions: S3 Tables storage and one
// compaction pass of the same bytes.
func Monthly(tableBytes int64) float64 {
	gb := float64(tableBytes) / bytesPerGB
	return roundUp(gb*usdPerTableGBMonth + gb*usdPerCompactedGB)
}

// WithMonthly adds the ongoing monthly cost of the table the job writes or reads.
func (e Estimate) WithMonthly(tableBytes int64) Estimate {
	e.MonthlyUSD = Monthly(tableBytes)
	e.Inputs = append(e.Inputs, fmt.Sprintf("%d table bytes kept at %.4f USD per GB-month plus %.3f USD per GB compacted (shown, not gated)",
		tableBytes, usdPerTableGBMonth, usdPerCompactedGB))
	return e
}

func withDefaults(r Rates) Rates {
	if r.RowsPerWorkerSecond <= 0 {
		r.RowsPerWorkerSecond = DefaultRates.RowsPerWorkerSecond
	}
	if r.TargetHours <= 0 {
		r.TargetHours = DefaultRates.TargetHours
	}
	if r.MaxWorkers <= 0 {
		r.MaxWorkers = DefaultRates.MaxWorkers
	}
	return r
}

func roundUp(v float64) float64 { return math.Ceil(v*10000) / 10000 }

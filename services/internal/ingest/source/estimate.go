package source

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
)

const (
	usdPerThousandRequests = 0.005
	usdPerGBMonth          = 0.023
	usdPerGBSecondLambda   = 0.0000133334
	usdPerGBBetweenRegions = 0.02
	copyBytesPerSecond     = 80e6
	copierMemoryGB         = 0.5
	landingDays            = 8
)

// Estimate is the cost of one copy before it starts, with what it counts.
type Estimate struct {
	ID      string   `json:"id"`
	Objects int64    `json:"objects"`
	Bytes   int64    `json:"bytes"`
	USD     float64  `json:"usd"`
	Inputs  []string `json:"inputs"`
}

// EstimateCopy prices the copy requests, the copier's Lambda time, 8 days of the landing copy and any Region change.
func EstimateCopy(p Plan, objects []Object, sourceRegion, stageRegion string) Estimate {
	var bytes int64
	for _, o := range objects {
		bytes += o.Size
	}
	gb := float64(bytes) / 1e9
	requests := float64(len(p.Items)+len(p.Completes)+len(objects)/1000+1) / 1000 * usdPerThousandRequests
	lambda := float64(bytes) / copyBytesPerSecond * copierMemoryGB * usdPerGBSecondLambda
	storage := gb * usdPerGBMonth * landingDays / 30
	usd := requests + lambda + storage
	inputs := []string{
		fmt.Sprintf("%d objects, %s, in %d copy steps", len(objects), formatBytes(bytes), len(p.Items)),
		fmt.Sprintf("%d day landing copy at %.3f USD per GB-month", landingDays, usdPerGBMonth),
		fmt.Sprintf("copier time at %.0f MB/s per copy step (estimate)", copyBytesPerSecond/1e6),
	}
	if sourceRegion != "" && sourceRegion != stageRegion {
		usd += gb * usdPerGBBetweenRegions
		inputs = append(inputs, fmt.Sprintf("transfer from %s to %s at %.2f USD per GB (to check)", sourceRegion, stageRegion, usdPerGBBetweenRegions))
	}
	return Estimate{ID: hashPlan(objects), Objects: int64(len(objects)), Bytes: bytes, USD: math.Ceil(usd*10000) / 10000, Inputs: inputs}
}

func hashPlan(objects []Object) string {
	h := sha256.New()
	for _, o := range objects {
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%s\n", o.Key, o.Size, o.ETag)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func formatBytes(n int64) string {
	units := []string{"bytes", "KB", "MB", "GB", "TB"}
	v, i := float64(n), 0
	for v >= 1000 && i < len(units)-1 {
		v, i = v/1000, i+1
	}
	if i == 0 {
		return fmt.Sprintf("%d bytes", n)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

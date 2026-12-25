// Package prices is CEAP's one price table: Glue, Athena, storage and every Bedrock model it calls, in US dollars.
package prices

import (
	"fmt"
	"strings"
)

const (
	GlueDPUHour        = 0.44
	GlueFlexDPUHour    = 0.29
	AthenaTB           = 5.0
	AthenaMinScanBytes = 10 << 20
	S3TablesGBMonth    = 0.0265
	S3StandardGBMonth  = 0.023
	S3VectorsGBMonth   = 0.06
	tokensPerThousand  = 1000
	tokensPerMillion   = 1_000_000
	bytesPerTB         = float64(1 << 40)
)

// Model is the price of one Bedrock model in US dollars per 1,000 input and output tokens.
type Model struct {
	InPer1K  float64
	OutPer1K float64
}

// InPerMillion is the input price per million tokens.
func (m Model) InPerMillion() float64 { return m.InPer1K * tokensPerMillion / tokensPerThousand }

// OutPerMillion is the output price per million tokens.
func (m Model) OutPerMillion() float64 { return m.OutPer1K * tokensPerMillion / tokensPerThousand }

// USD is the cost of one call's tokens.
func (m Model) USD(in, out int) float64 {
	return float64(in)/tokensPerThousand*m.InPer1K + float64(out)/tokensPerThousand*m.OutPer1K
}

var models = map[string]Model{
	"anthropic.claude-haiku-4-5":          {InPer1K: 0.001, OutPer1K: 0.005},
	"anthropic.claude-sonnet-4-6":         {InPer1K: 0.003, OutPer1K: 0.015},
	"anthropic.claude-3-haiku":            {InPer1K: 0.00025, OutPer1K: 0.00125},
	"amazon.nova-lite":                    {InPer1K: 0.00006, OutPer1K: 0.00024},
	"amazon.nova-pro":                     {InPer1K: 0.0008, OutPer1K: 0.0032},
	"amazon.titan-embed-text-v2":          {InPer1K: 0.00002},
	"amazon.nova-2-multimodal-embeddings": {InPer1K: 0.000135},
}

// Price is the model's price; a model id with a region prefix (us.) or a version suffix (-v1:0) maps to its base id,
// and an unknown model is an error, never a guess.
func Price(model string) (Model, error) {
	base := baseID(model)
	for prefix, p := range models {
		if base == prefix || strings.HasPrefix(base, prefix+"-") || strings.HasPrefix(base, prefix+":") {
			return p, nil
		}
	}
	return Model{}, fmt.Errorf("no price for model %q", model)
}

func baseID(model string) string {
	if i := strings.Index(model, "."); i > 0 && !strings.Contains(model[:i], "-") && model[:i] != "amazon" && model[:i] != "anthropic" {
		return model[i+1:]
	}
	return model
}

// GlueUSD is the cost of a Glue run of dpuSeconds at the standard or the Flex rate.
func GlueUSD(dpuSeconds float64, flex bool) float64 {
	rate := GlueDPUHour
	if flex {
		rate = GlueFlexDPUHour
	}
	return dpuSeconds / 3600 * rate
}

// AthenaUSD is the cost of one query: its scanned bytes, at least the 10 MB Athena bills.
func AthenaUSD(scanned int64) float64 {
	return float64(max(scanned, AthenaMinScanBytes)) / bytesPerTB * AthenaTB
}

// SageMakerHour is the on-demand price of one SageMaker instance hour in us-east-1, read from the AWS Price List API on
// 2026-12-24 at 20:56Z; training, hosting and transform list the same prices for these types. Lane S reads the rest at build.
// The CPU training machines a train run may size up to were read the same way on 2026-12-25 at 17:30Z.
var SageMakerHour = map[string]float64{
	"ml.m5.large":     0.115,
	"ml.m5.xlarge":    0.23,
	"ml.m5.2xlarge":   0.461,
	"ml.m5.4xlarge":   0.922,
	"ml.r6i.4xlarge":  1.2096,
	"ml.r6i.8xlarge":  2.4192,
	"ml.r6i.16xlarge": 4.8384,
	"ml.r6i.24xlarge": 7.2576,
	"ml.r6i.32xlarge": 9.6768,
	"ml.g5.xlarge":    1.408,
}

// SageMakerUSD is the largest cost of instances of one type for some hours; an unknown type reads as the dearest known.
func SageMakerUSD(instance string, count int, hours float64) float64 {
	price, ok := SageMakerHour[instance]
	if !ok {
		for _, p := range SageMakerHour {
			price = max(price, p)
		}
	}
	return price * float64(max(count, 1)) * hours
}

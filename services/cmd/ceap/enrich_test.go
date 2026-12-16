package main

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestFormatEnrichShowsMaskedAccuracyAndCost(t *testing.T) {
	got := formatEnrich(gen.EnrichSummary{MinConfidence: 0.8, Calls: 20, Fills: 18, SpentUsd: 0.0042, EstimatedUsd: 0.0114, CapUsd: 2,
		Masked: []gen.MaskedCheck{{Filled: 18, Correct: 17}}})
	if got != "enrich (>= 0.80)  20 calls, 18 fills, masked accuracy 0.94, spent $0.0042, a real run about $0.0114, cap $2.00 a day" {
		t.Fatalf("%q", got)
	}
	if !strings.Contains(formatEnrich(gen.EnrichSummary{}), "masked accuracy n/a") {
		t.Fatal("no masked fills")
	}
}

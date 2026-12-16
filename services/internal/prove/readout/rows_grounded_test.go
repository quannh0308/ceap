package readout

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

func TestGroundedAccuracyCountsOnlyFilledMaskedValues(t *testing.T) {
	if buildGrounded(nil) != nil {
		t.Fatal("a readout without grounded checks has an enrich section")
	}
	g := buildGrounded([]chooser.MaskedCheck{{Masked: 20, Filled: 16, Correct: 12}, {Masked: 20, Filled: 4, Correct: 4}})
	if g.Checked != 20 || g.MaskedAccuracy != 0.8 || g.Coverage != 0.5 {
		t.Fatalf("grounded %+v", g)
	}
}

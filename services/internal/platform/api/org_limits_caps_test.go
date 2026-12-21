package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestExperimentCapsReadInCentsAndStayUnsetWhenNotGiven(t *testing.T) {
	usd, trials := float32(0.02), 3
	l := readLimitsInput(gen.LimitsInput{ExperimentUsd: &usd, ExperimentTrials: &trials})
	if *l.ExperimentUSD != 0.02 || *l.ExperimentTrials != 3 {
		t.Fatalf("%v %v", *l.ExperimentUSD, *l.ExperimentTrials)
	}
	if back := convertLimitsInput(l); *back.ExperimentUsd != 0.02 || *back.ExperimentTrials != 3 {
		t.Fatalf("%+v", back)
	}
	if none := readLimitsInput(gen.LimitsInput{}); none.ExperimentUSD != nil || none.ExperimentTrials != nil {
		t.Fatalf("unset caps keep the spec defaults: %+v", none)
	}
}

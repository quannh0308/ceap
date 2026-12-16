package chooser

import (
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

func TestEstimateOnline(t *testing.T) {
	online := &program.Rank{Model: "m", Serving: program.ServingOnline}
	tests := []struct {
		name string
		rank *program.Rank
		rows int
		want *OnlineCost
	}{
		{"no rank", nil, 1000, nil},
		{"batch", &program.Rank{Model: "m"}, 1000, nil},
		{"a million records", online, 1_000_000, &OnlineCost{ScoresPerMonth: 1_000_000, USDPerMonth: 1.08}},
		{"ten million records", online, 10_000_000, &OnlineCost{ScoresPerMonth: 10_000_000, USDPerMonth: 10.83}},
		{"empty dataset", online, 0, &OnlineCost{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, estimateOnline(program.Spec{Rank: tt.rank}, tt.rows)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestSummarizePreviewAddsTheOnlineCostOutsideTheRunCost(t *testing.T) {
	spec := program.Spec{Rank: &program.Rank{Model: "m", Serving: program.ServingOnline}}
	p := SummarizePreview(PreviewInput{Spec: spec, Counts: Counts{DatasetRows: 2_000_000}})
	if p.Cost.Online == nil || p.Cost.Online.USDPerMonth != 2.17 || p.Cost.USD != 0 {
		t.Fatalf("cost %+v online %+v", p.Cost, p.Cost.Online)
	}
}

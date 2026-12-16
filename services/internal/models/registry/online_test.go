package registry

import (
	"math"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

func TestMergeFeaturesPrefersTheRecordThenTheLookupThenZero(t *testing.T) {
	names := []string{"a", "b", "c", "d"}
	lookup := map[string]float64{"a": 1, "b": 2, "d": math.NaN()}
	record := map[string]float64{"b": 5, "d": math.NaN()}
	row, cold := MergeFeatures(names, lookup, record)
	want := map[string]float64{"a": 1, "b": 5, "c": 0, "d": 0}
	if diff := cmp.Diff(want, row); diff != "" || cold {
		t.Fatalf("cold=%v row mismatch (-want +got):\n%s", cold, diff)
	}
	if _, cold := MergeFeatures(names, nil, record); !cold {
		t.Fatal("no lookup row must flag a cold subject")
	}
}

func TestMeasureAgreement(t *testing.T) {
	tests := []struct {
		name  string
		pairs []ScorePair
		want  Agreement
	}{
		{"empty", nil, Agreement{}},
		{"all agree", []ScorePair{{0.5, 0.505}, {0.2, 0.2}}, Agreement{Pairs: 2, Agreed: 2, Share: 1, LeaveShadow: true}},
		{"one off", []ScorePair{{0.5, 0.52}, {0.2, 0.2}}, Agreement{Pairs: 2, Agreed: 1, Share: 0.5}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, MeasureAgreement(tt.pairs)); diff != "" {
				t.Fatalf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestLeaveShadowOnlyWhenTheRuleHolds(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		pairs := rapid.SliceOf(rapid.Custom(func(t *rapid.T) ScorePair {
			return ScorePair{rapid.Float64Range(0, 1).Draw(t, "o"), rapid.Float64Range(0, 1).Draw(t, "b")}
		})).Draw(t, "pairs")
		a := MeasureAgreement(pairs)
		agreed := 0
		for _, p := range pairs {
			if math.Abs(p.Online-p.Batch) <= AgreeWithin {
				agreed++
			}
		}
		rule := len(pairs) > 0 && float64(agreed) >= AgreeShare*float64(len(pairs))
		if a.LeaveShadow != rule {
			t.Fatalf("leave shadow %v, rule %v for %d of %d", a.LeaveShadow, rule, agreed, len(pairs))
		}
	})
}

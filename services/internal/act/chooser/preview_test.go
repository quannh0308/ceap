package chooser

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

func catalogSpec() program.Spec {
	spec := buildSpec("auto_fill", "ask")
	spec.Eligibility.Exclude = []string{"discontinued"}
	spec.Arbitration.Budget = map[string]float64{"asks_per_owner_per_day": 20, "api_spend_usd_per_day": 5}
	return spec
}

func TestSummarizePreviewCountsEveryTotal(t *testing.T) {
	eligible := buildGaps("a", "b", "c")
	eligible[2].Subject = "sa"
	props := []Proposal{
		{GapID: "a", Subject: "sa", Kind: "auto_fill", Note: NoteNoExecutor},
		{GapID: "b", Subject: "sb", Kind: "ask"},
		{GapID: "c", Subject: "sa", Kind: KindNone},
	}
	sample := append(buildGaps("x9"), eligible...)
	got := SummarizePreview(PreviewInput{
		Spec:     catalogSpec(),
		Counts:   Counts{DatasetRows: 4000, Gaps: 14, Subjects: 13, NotEligible: map[string]int{"exclude:discontinued": 11}},
		Eligible: eligible, Proposals: props, Sample: sample,
		Cost: Cost{GlueDPUSeconds: 240, AthenaBytes: 10 << 20},
	})
	want := Preview{
		DatasetRows: 4000, GapsFound: 14, Subjects: 13, EligibleGaps: 3, EligibleSubjects: 2, HoldoutEstimate: 0,
		NotEligible: map[string]int{"exclude:discontinued": 11, "cooldown": 0},
		Proposed:    map[string]int{"auto_fill": 1, "ask": 1, "none": 1},
		Notes:       map[string]int{NoteNoExecutor: 1},
		Budget:      []BudgetUse{{Key: "asks_per_owner_per_day", Proposed: 1, Cap: 20, DaysNeeded: 1}},
		Cost:        PreviewCost{USD: 0.03, Cost: Cost{GlueDPUSeconds: 240, AthenaBytes: 10 << 20}},
		Sample: []SampleGap{
			{GapID: "a", Subject: "sa", Field: "f", Eligible: true, Proposed: "auto_fill"},
			{GapID: "b", Subject: "sb", Field: "f", Eligible: true, Proposed: "ask", Question: "Could you tell us the f for sb?"},
			{GapID: "c", Subject: "sa", Field: "f", Eligible: true, Proposed: "none"},
			{GapID: "x9", Subject: "sx9", Field: "f"},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("preview (-want +got):\n%s", diff)
	}
}

func TestBudgetDaysNeeded(t *testing.T) {
	cases := []struct {
		key      string
		subjects []string
		want     BudgetUse
	}{
		{"asks_per_owner_per_day", []string{"a", "b", "c", "d", "e"}, BudgetUse{Proposed: 5, Cap: 2, DaysNeeded: 3}},
		{"asks_per_owner_per_day", nil, BudgetUse{Proposed: 0, Cap: 2, DaysNeeded: 0}},
		{"asks_per_person_per_day", []string{"a", "b", "a", "c", "a"}, BudgetUse{Proposed: 5, Cap: 2, DaysNeeded: 2}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s/%d", tc.key, len(tc.subjects)), func(t *testing.T) {
			spec := buildSpec("ask", "hold")
			spec.Arbitration.Budget = map[string]float64{tc.key: 2, "holds_per_day": 1, "job_reruns_per_day": 1}
			var props []Proposal
			for i, s := range tc.subjects {
				props = append(props, Proposal{GapID: fmt.Sprint(i), Subject: s, Kind: "ask"})
			}
			got := summarizeBudget(spec, props)
			tc.want.Key = tc.key
			want := []BudgetUse{tc.want, {Key: "holds_per_day", Cap: 1}}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Fatalf("budget (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHoldoutEstimateRoundsTheShare(t *testing.T) {
	for _, tc := range []struct {
		subjects int
		holdout  float64
		want     int
	}{{50, 0.1, 5}, {1201, 0.1, 120}, {4, 0.1, 0}, {5, 0.1, 1}, {0, 0.5, 0}} {
		spec := buildSpec("ask")
		spec.Holdout = tc.holdout
		gaps := manyGaps(tc.subjects)
		for i := range gaps {
			gaps[i].Subject = gaps[i].GapID
		}
		if got := SummarizePreview(PreviewInput{Spec: spec, Eligible: gaps}).HoldoutEstimate; got != tc.want {
			t.Fatalf("%d subjects at %g: holdout %d, want %d", tc.subjects, tc.holdout, got, tc.want)
		}
	}
}

func TestSampleKeepsTheFirstTwentyGapsByID(t *testing.T) {
	gaps := manyGaps(30)
	for i, j := 0, len(gaps)-1; i < j; i, j = i+1, j-1 {
		gaps[i], gaps[j] = gaps[j], gaps[i]
	}
	got := buildSample(gaps, nil)
	if len(got) != MaxSampleGaps || got[0].GapID != "g0000000" || got[19].GapID != "g0000019" {
		t.Fatalf("sample %v", got)
	}
}

func TestSampleShowsTheFilledValueAndTheQuestion(t *testing.T) {
	gaps := []Gap{{GapID: "a", Subject: "85123A", Field: "description"}, {GapID: "b", Subject: "o-9", Field: "review_score"}, {GapID: "c", Subject: "x", Field: "description"}}
	props := []Proposal{{GapID: "a", Kind: kindAutoFill, Value: "WHITE HANGING HEART"}, {GapID: "b", Kind: kindAsk, Value: "ignored"}}
	want := []SampleGap{
		{GapID: "a", Subject: "85123A", Field: "description", Proposed: kindAutoFill, Value: "WHITE HANGING HEART"},
		{GapID: "b", Subject: "o-9", Field: "review_score", Proposed: kindAsk, Question: "Could you tell us the review score for o-9?"},
		{GapID: "c", Subject: "x", Field: "description"},
	}
	if diff := cmp.Diff(want, buildSample(gaps, props)); diff != "" {
		t.Fatalf("sample (-want +got):\n%s", diff)
	}
}

func TestSampleShowsAGroundedFillWithItsCitations(t *testing.T) {
	gaps := []Gap{{GapID: "a", Subject: "85123A", Field: "description"}, {GapID: "b", Subject: "22142", Field: "description"}}
	props := []Proposal{
		{GapID: "a", Kind: kindEnrich, Value: "WHITE HEART", Source: "grounded in 1 passages\ncat/85123A@0: Item 85123A white heart"},
		{GapID: "b", Kind: kindEnrich},
	}
	got := buildSample(gaps, props)
	if got[0].Value != "WHITE HEART" || len(got[0].Citations) != 1 || got[0].Citations[0] != "cat/85123A@0: Item 85123A white heart" || got[1].Citations != nil {
		t.Fatalf("sample %+v", got)
	}
}

func TestEstimateUSD(t *testing.T) {
	for _, tc := range []struct {
		cost Cost
		want float64
	}{{Cost{}, 0}, {Cost{GlueDPUSeconds: 3600}, 0.44}, {Cost{AthenaBytes: 1 << 40}, 5}, {Cost{GlueDPUSeconds: 900, AthenaBytes: 1 << 39}, 2.61}, {Cost{GlueDPUSeconds: 3600, ModelUSD: 0.00421}, 0.4442}} {
		if got := estimateUSD(tc.cost); got != tc.want {
			t.Fatalf("cost %+v: %v, want %v", tc.cost, got, tc.want)
		}
	}
}

func TestPreviewCountsAddUp(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		spec := catalogSpec()
		spec.Eligibility.CooldownDays = 30
		reasons := []string{"", "", "exclude:discontinued", "cooldown"}
		n := rapid.IntRange(0, 60).Draw(t, "gaps")
		all := manyGaps(n)
		counts := Counts{Gaps: n, NotEligible: map[string]int{}}
		var eligible []Gap
		for i := range all {
			all[i].Subject = rapid.SampledFrom([]string{"a", "b", "c", "d"}).Draw(t, "subject")
			reason := rapid.SampledFrom(reasons).Draw(t, "reason")
			all[i].Eligible = reason == ""
			if all[i].Eligible {
				eligible = append(eligible, all[i])
			} else {
				counts.NotEligible[reason]++
			}
		}
		est := map[string]Estimator{"auto_fill": tableEstimator(rapid.MapOf(rapid.StringMatching(`auto_fill/g00000[0-5][0-9]`), rapid.Bool()).Draw(t, "applies"))}
		props, err := ProposeActions(context.Background(), testRun, spec, all, est, allEnabled)
		if err != nil {
			t.Fatal(err)
		}
		p := SummarizePreview(PreviewInput{Spec: spec, Counts: counts, Eligible: eligible, Proposals: props, Sample: all})
		checkCountsAddUp(t, p)
	})
}

func checkCountsAddUp(t *rapid.T, p Preview) {
	excluded, proposed := 0, 0
	for _, c := range p.NotEligible {
		excluded += c
	}
	for _, c := range p.Proposed {
		proposed += c
	}
	if p.EligibleGaps+excluded != p.GapsFound || proposed != p.EligibleGaps {
		t.Fatalf("eligible %d + excluded %d != found %d, or proposed %d != eligible", p.EligibleGaps, excluded, p.GapsFound, proposed)
	}
	if len(p.Sample) > MaxSampleGaps || p.EligibleSubjects > p.EligibleGaps {
		t.Fatalf("sample %d, eligible subjects %d", len(p.Sample), p.EligibleSubjects)
	}
}

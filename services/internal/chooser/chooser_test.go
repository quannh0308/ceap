package chooser

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/program"
)

var testRun = RunRef{RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2E", ProgramID: "catalog-fill", Mode: "dry_run", RunDay: "2026-12-09", ProgramVersion: 3}

type fakeEstimator struct {
	applies map[string]bool
	err     error
	seen    [][]string
}

func (f *fakeEstimator) EstimateGaps(_ context.Context, _ RunRef, _ program.Action, gaps []Gap) (map[string]Estimate, error) {
	ids := make([]string, len(gaps))
	out := map[string]Estimate{}
	for i, g := range gaps {
		ids[i] = g.GapID
		out[g.GapID] = Estimate{Applies: f.applies[g.GapID], Confidence: 0.9, Note: "fake", Value: "v-" + g.GapID, Source: "fake"}
	}
	f.seen = append(f.seen, ids)
	return out, f.err
}

func buildSpec(kinds ...string) program.Spec {
	spec := program.Spec{Holdout: 0.1}
	for _, k := range kinds {
		spec.Actions = append(spec.Actions, program.Action{Kind: k})
	}
	return spec
}

func buildGaps(ids ...string) []Gap {
	gaps := make([]Gap, len(ids))
	for i, id := range ids {
		gaps[i] = Gap{GapID: id, Subject: "s" + id, Field: "f", Eligible: id[0] != 'x'}
	}
	return gaps
}

func confidence(v float64) *float64 { return &v }

func TestProposeActionsWalksTheSpecInOrder(t *testing.T) {
	first := &fakeEstimator{applies: map[string]bool{"a": true}}
	second := &fakeEstimator{applies: map[string]bool{"b": true, "a": true}}
	est := map[string]Estimator{"auto_fill": first, "ask": second}
	got, err := ProposeActions(context.Background(), testRun, buildSpec("auto_fill", "ask"), buildGaps("a", "b", "c", "x1"), est)
	if err != nil {
		t.Fatal(err)
	}
	want := []Proposal{
		{GapID: "a", Subject: "sa", Field: "f", Kind: "auto_fill", Note: "fake", Value: "v-a", Source: "fake", Confidence: confidence(0.9)},
		{GapID: "b", Subject: "sb", Field: "f", Kind: "ask", Note: "fake", Value: "v-b", Source: "fake", Confidence: confidence(0.9)},
		{GapID: "c", Subject: "sc", Field: "f", Kind: KindNone},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("proposals (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([][]string{{"a", "b", "c"}}, first.seen); diff != "" {
		t.Fatalf("first estimator saw (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([][]string{{"b", "c"}}, second.seen); diff != "" {
		t.Fatalf("second estimator saw only the open gaps (-want +got):\n%s", diff)
	}
}

func TestProposeActionsMarksKindsWithoutAnEstimator(t *testing.T) {
	never := &fakeEstimator{}
	est := map[string]Estimator{"auto_fill": never}
	got, err := ProposeActions(context.Background(), testRun, buildSpec("auto_fill", "ask", "hold"), buildGaps("a", "b"), est)
	if err != nil {
		t.Fatal(err)
	}
	want := []Proposal{
		{GapID: "a", Subject: "sa", Field: "f", Kind: "ask", Note: NoteNoExecutor},
		{GapID: "b", Subject: "sb", Field: "f", Kind: "ask", Note: NoteNoExecutor},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("proposals (-want +got):\n%s", diff)
	}
}

func TestProposeActionsHandlesEdgeCases(t *testing.T) {
	cases := []struct {
		name string
		spec program.Spec
		gaps []Gap
		est  map[string]Estimator
		want error
		n    int
	}{
		{"no gaps", buildSpec("ask"), nil, nil, nil, 0},
		{"only ineligible gaps", buildSpec("ask"), buildGaps("x1", "x2"), nil, nil, 0},
		{"the estimator fails", buildSpec("ask"), buildGaps("a"), map[string]Estimator{"ask": &fakeEstimator{err: errors.New("boom")}}, ErrEstimateFailed, 0},
		{"exactly the limit", buildSpec("ask"), manyGaps(MaxEligibleGaps), nil, nil, MaxEligibleGaps},
		{"over the limit", buildSpec("ask"), manyGaps(MaxEligibleGaps + 1), nil, ErrTooManyGaps, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ProposeActions(context.Background(), testRun, tc.spec, tc.gaps, tc.est)
			if !errors.Is(err, tc.want) || len(got) != tc.n {
				t.Fatalf("got %d proposals, err %v; want %d, %v", len(got), err, tc.n, tc.want)
			}
		})
	}
}

func manyGaps(n int) []Gap {
	gaps := make([]Gap, n)
	for i := range gaps {
		gaps[i] = Gap{GapID: fmt.Sprintf("g%07d", i), Subject: "s", Field: "f", Eligible: true}
	}
	return gaps
}

type tableEstimator map[string]bool

func (e tableEstimator) EstimateGaps(_ context.Context, _ RunRef, a program.Action, gaps []Gap) (map[string]Estimate, error) {
	out := map[string]Estimate{}
	for _, g := range gaps {
		out[g.GapID] = Estimate{Applies: e[a.Kind+"/"+g.GapID]}
	}
	return out, nil
}

func TestProposalIsTheFirstActionThatApplies(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		kinds := rapid.SliceOfNDistinct(rapid.SampledFrom(program.ActionKinds), 1, 4, rapid.ID[string]).Draw(t, "kinds")
		ids := rapid.SliceOfNDistinct(rapid.StringMatching(`[a-z][0-9]{2}`), 0, 30, rapid.ID[string]).Draw(t, "ids")
		applies := tableEstimator{}
		est := map[string]Estimator{}
		for _, k := range kinds {
			if rapid.Bool().Draw(t, "registered") {
				est[k] = applies
			}
			for _, id := range ids {
				applies[k+"/"+id] = rapid.Bool().Draw(t, "applies")
			}
		}
		gaps := buildGaps(ids...)
		got, err := ProposeActions(context.Background(), testRun, buildSpec(kinds...), gaps, est)
		if err != nil {
			t.Fatal(err)
		}
		checkFirstApplies(t, kinds, est, applies, gaps, got)
	})
}

func checkFirstApplies(t *rapid.T, kinds []string, est map[string]Estimator, applies tableEstimator, gaps []Gap, got []Proposal) {
	byID := map[string]Proposal{}
	for _, p := range got {
		byID[p.GapID] = p
	}
	for _, g := range gaps {
		want := KindNone
		for _, k := range kinds {
			if _, ok := est[k]; !ok || applies[k+"/"+g.GapID] {
				want = k
				break
			}
		}
		p, ok := byID[g.GapID]
		if ok != g.Eligible || (ok && p.Kind != want) {
			t.Fatalf("gap %s eligible %v: proposal %+v, want kind %s", g.GapID, g.Eligible, p, want)
		}
	}
}

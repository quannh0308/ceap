package chooser

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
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

var allEnabled = Connected{AskChannels: map[string]bool{"email": true, "webhook": true}}

func optionsOf(props []Proposal) [][]Option {
	out := make([][]Option, len(props))
	for i := range props {
		out[i], props[i].Choice = props[i].Choice.Considered, nil
	}
	return out
}

func TestProposeActionsPicksTheHighestValue(t *testing.T) {
	fill := &fakeEstimator{applies: map[string]bool{"a": true}}
	spec := buildSpec("auto_fill", "ask")
	spec.Actions[1].Channel = "email"
	got, err := ProposeActions(context.Background(), testRun, spec, buildGaps("a", "b", "x1"), map[string]Estimator{"auto_fill": fill}, allEnabled)
	if err != nil {
		t.Fatal(err)
	}
	options := optionsOf(got)
	want := []Proposal{
		{GapID: "a", Subject: "sa", Field: "f", Kind: "auto_fill", Note: "fake", Value: "v-a", Source: "fake", Confidence: confidence(0.9)},
		{GapID: "b", Subject: "sb", Field: "f", Kind: "ask"},
	}
	if diff := cmp.Diff(want, got, cmpopts.EquateApprox(0, 1e-9)); diff != "" {
		t.Fatalf("proposals (-want +got):\n%s", diff)
	}
	wantB := []Option{{Kind: "auto_fill", Cost: 0.01, Reason: "fake"}, {Kind: "ask", PSuccess: 0.2, Cost: 0.1, EV: 0.1, Available: true}}
	if diff := cmp.Diff(wantB, options[1], cmpopts.EquateApprox(0, 1e-9)); diff != "" {
		t.Fatalf("options of b (-want +got):\n%s", diff)
	}
	if a := options[0][0]; a.Reason != "" || a.EV < 0.889 || a.EV > 0.891 || options[0][1].Reason != ReasonLower {
		t.Fatalf("options of a = %+v", options[0])
	}
	if diff := cmp.Diff([][]string{{"a", "b"}}, fill.seen); diff != "" {
		t.Fatalf("estimator saw (-want +got):\n%s", diff)
	}
}

func TestProposeActionsRecordsWhyNothingWasChosen(t *testing.T) {
	expensive, response := 0.5, 0.2
	spec := buildSpec("ask", "ask", "ticket")
	spec.Actions[0].Channel, spec.Actions[1].Channel = "sms", "email"
	spec.Actions[1].Cost, spec.Actions[1].ExpectedResponse = &expensive, &response
	got, err := ProposeActions(context.Background(), testRun, spec, buildGaps("a"), nil, allEnabled)
	if err != nil {
		t.Fatal(err)
	}
	options := optionsOf(got)
	if diff := cmp.Diff([]Proposal{{GapID: "a", Subject: "sa", Field: "f", Kind: KindNone, Note: ReasonNoChannel}}, got); diff != "" {
		t.Fatalf("proposals (-want +got):\n%s", diff)
	}
	reasons := []string{options[0][0].Reason, options[0][1].Reason, options[0][2].Reason}
	if diff := cmp.Diff([]string{ReasonNoChannel, ReasonNotWorth, NoteNoExecutor}, reasons); diff != "" {
		t.Fatalf("reasons (-want +got):\n%s", diff)
	}
}

func TestChooseActionBreaksTiesBySpecOrder(t *testing.T) {
	options := []Option{
		{Kind: "ask", EV: 0.3, Available: true},
		{Kind: "auto_fill", EV: 0.3, Available: true},
		{Kind: "hold", EV: 0.9},
	}
	c := ChooseAction(options)
	if c.Index != 0 || c.Chosen.Kind != "ask" || c.Considered[1].Reason != ReasonLower || c.Considered[2].Available {
		t.Fatalf("choice = %+v", c)
	}
	if none := ChooseAction(nil); none.Index != -1 || none.Chosen.Kind != KindNone {
		t.Fatalf("empty choice = %+v", none)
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
		{"the estimator fails", buildSpec("auto_fill"), buildGaps("a"), map[string]Estimator{"auto_fill": &fakeEstimator{err: errors.New("boom")}}, ErrEstimateFailed, 0},
		{"exactly the limit", buildSpec("ask"), manyGaps(MaxEligibleGaps), nil, nil, MaxEligibleGaps},
		{"over the limit keeps the run's cap", buildSpec("ask"), manyGaps(MaxEligibleGaps + 1), nil, nil, MaxEligibleGaps},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ProposeActions(context.Background(), testRun, tc.spec, tc.gaps, tc.est, allEnabled)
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
		out[g.GapID] = Estimate{Applies: e[a.Kind+"/"+g.GapID], Confidence: 0.95}
	}
	return out, nil
}

func drawOptions(t *rapid.T) []Option {
	n := rapid.IntRange(0, 6).Draw(t, "n")
	options := make([]Option, n)
	for i := range options {
		ev := float64(rapid.IntRange(-4, 4).Draw(t, "ev")) / 4
		options[i] = Option{Kind: rapid.SampledFrom(program.ActionKinds).Draw(t, "kind"), EV: ev, Available: rapid.Bool().Draw(t, "available")}
	}
	return options
}

func beatsChoice(c Choice, i int, o Option) bool {
	if !o.Available || o.EV <= 0 {
		return c.Index == i
	}
	return c.Index < 0 || o.EV > c.Chosen.EV || (o.EV == c.Chosen.EV && i < c.Index)
}

func TestChosenActionHasTheHighestValueAboveZero(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		options := drawOptions(t)
		c := ChooseAction(options)
		for i, o := range options {
			if beatsChoice(c, i, o) {
				t.Fatalf("option %d %+v breaks the choice %+v", i, o, c)
			}
		}
		if c.Index < 0 && c.Chosen.Kind != KindNone {
			t.Fatalf("no index but kind %s", c.Chosen.Kind)
		}
	})
}

func TestConnectedEnablesKinds(t *testing.T) {
	cases := []struct {
		action program.Action
		ok     bool
		reason string
	}{
		{program.Action{Kind: "auto_fill"}, true, ""},
		{program.Action{Kind: "ask", Channel: "email"}, true, ""},
		{program.Action{Kind: "ask", Channel: "sms"}, false, ReasonNoChannel},
		{program.Action{Kind: "hold"}, true, ""},
		{program.Action{Kind: "route"}, true, ""},
		{program.Action{Kind: "enrich", Method: "app:rag-enrich/grounded"}, true, ""},
		{program.Action{Kind: "ticket"}, false, NoteNoExecutor},
		{program.Action{Kind: "ask", Mode: program.AskModePlaceHour, Channel: "sms"}, true, ""},
		{program.Action{Kind: "price_test", Mode: program.PriceTestLetter}, true, ""},
	}
	for _, c := range cases {
		ok, reason := allEnabled.CheckEnabled(c.action)
		if ok != c.ok || reason != c.reason {
			t.Fatalf("%+v: got %v %q", c.action, ok, reason)
		}
	}
}

func TestHoldAppliesOnlyAtOrAboveTheMinScore(t *testing.T) {
	minScore, high, low := 0.8, 0.9, 0.5
	a := program.Action{Kind: "hold", MinScore: &minScore}
	above := buildOption(Gap{GapID: "a", Score: &high}, a, Estimate{}, false, allEnabled)
	if !above.Available || above.PSuccess != high {
		t.Fatalf("above %+v", above)
	}
	below := buildOption(Gap{GapID: "b", Score: &low}, a, Estimate{}, false, allEnabled)
	if below.Available || below.Reason != ReasonBelowScore {
		t.Fatalf("below %+v", below)
	}
	if none := buildOption(Gap{GapID: "c"}, a, Estimate{}, false, allEnabled); none.Available {
		t.Fatalf("no score %+v", none)
	}
}

func TestRouteProposalCarriesTheGapDetail(t *testing.T) {
	detail := `{"reason":"short","rows":"8","expected_rows":"40"}`
	g := Gap{GapID: "g", Subject: "2026-01-05", Field: "partition", Detail: detail, Eligible: true}
	c := Choice{Index: 0, Chosen: Option{Kind: "route", Available: true}}
	for _, a := range []program.Action{{Kind: "route"}, {Kind: "ask", Mode: program.AskModePlaceHour}, {Kind: "price_test", Mode: program.PriceTestRoute}} {
		c.Chosen.Kind = a.Kind
		if p := buildProposal(g, c, []map[string]Estimate{nil}, []program.Action{a}); p.Value != detail {
			t.Fatalf("%s value %q", a.Kind, p.Value)
		}
	}
	for _, a := range []program.Action{{Kind: "fix"}, {Kind: "ask", Channel: "email"}} {
		c.Chosen.Kind = a.Kind
		if p := buildProposal(g, c, []map[string]Estimate{nil}, []program.Action{a}); p.Value != "" {
			t.Fatalf("%s value %q", a.Kind, p.Value)
		}
	}
}

package api

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func feeQuestions(role string) cube.Questions {
	fee := cube.Asked{Question: cube.Question{ID: "peak_fee_extra", Lever: cube.ActSetPrice, Actionability: 0.3, Readiness: cube.NeedsTest, Method: cube.MethodTest,
		Slots: map[string]string{"hours": "16:00 to 19:59"}},
		Answer: cube.Answer{Strength: cube.StrengthObserved, Text: "Extra is above 0 on weekday rides 16:00 to 19:59.", Numbers: map[string]float64{"from_hour": 16, "to_hour": 19}}}
	change := cube.Asked{Question: cube.Question{ID: "change_fare_per_mile_2012-09", Lever: cube.ActSetPrice, Actionability: 0.3, Readiness: cube.ReadyNow},
		Answer: cube.Answer{Strength: cube.StrengthEstimated, Text: "No change in rides larger than 10.2% found."}}
	g := passingGuidance()
	return cube.Questions{Dataset: "nyc_yellow", Shape: cube.ShapeTrip, Role: role, Asked: []cube.Asked{fee, change}, Guidance: &g,
		Roles: []cube.Role{{ID: "operator", Name: "Trip operator", Acts: []string{cube.ActMove}}, {ID: "regulator", Name: "Regulator", Acts: []string{cube.ActSetPrice}}}}
}

func TestTheSetPriceActionIsAPriceTestLetterThatBecomesAValidProgram(t *testing.T) {
	qs := feeQuestions("operator")
	p := cube.Plan{Dataset: "nyc_yellow", Place: "pu_location_id", Shape: cube.ShapeTrip}
	a := priceTestAction(qs, home.Family{}, p, cube.ActSetPrice)
	if a == nil || a.Kind != cube.KindPriceTest || a.Effect != program.EffectUntilRead || a.Guidance == nil || a.PriceTest.Mode != program.PriceTestLetter {
		t.Fatalf("action %+v", a)
	}
	if !hasIDs(a.Evidence, a.QuestionID, "peak_fee_extra", "change_fare_per_mile_2012-09") {
		t.Fatalf("the evidence ids changed: %s %v", a.QuestionID, a.Evidence)
	}
	if ok, why := acceptCheck(*a, qs.Guidance); !ok {
		t.Fatalf("refused %q", why)
	}
	b, err := program.PriceTestBundle(priceTestPlan(p, *a, "owner", false))
	if err != nil {
		t.Fatal(err)
	}
	if problems, _ := program.ValidateRules(b); len(problems) > 0 {
		t.Fatalf("rules %+v", problems)
	}
	text := acceptWords(program.Version{ID: b.Spec.Program, SpecYAML: b.SpecYAML, GapsSQL: b.GapsSQL}, false)
	for _, want := range []string{"CEAP sends nothing and runs nothing", "To: the regulator", "16:00, 17:00, 18:00, 19:00", "(estimated from a change)", program.EffectUntilRead} {
		if !strings.Contains(text, want) {
			t.Errorf("the accept text lacks %q:\n%s", want, text)
		}
	}
	if priceTestAction(qs, home.Family{}, p, "move") != nil {
		t.Fatal("another id found the price test")
	}
}

func hasIDs(evidence []string, lead string, want ...string) bool {
	ids := strings.Join(append([]string{lead}, evidence...), ",")
	for _, w := range want {
		if !strings.Contains(ids, w) {
			return false
		}
	}
	return true
}

func TestAPriceTestIsRefusedWithoutPairsPowerEvidenceOrHours(t *testing.T) {
	c := cube.PriceTestCard{Mode: program.PriceTestLetter, Evidence: []program.Evidence{{Text: "x", Strength: cube.StrengthObserved}}, Hours: []int{17}}
	g := passingGuidance()
	if ok, why := priceTestCheck(c, &g); !ok {
		t.Fatalf("refused %q", why)
	}
	failed := g
	failed.Power.Passed = false
	refused := g
	refused.Refused = "the zones touch"
	noEvidence, noHours := c, c
	noEvidence.Evidence, noHours.Hours = nil, nil
	for name, tc := range map[string]struct {
		c cube.PriceTestCard
		g *cube.Guidance
	}{"no pairs": {c, nil}, "empty pairs": {c, &cube.Guidance{}}, "failed power": {c, &failed}, "refused pairs": {c, &refused},
		"no evidence": {noEvidence, &g}, "no hours": {noHours, &g}} {
		if ok, _ := priceTestCheck(tc.c, tc.g); ok {
			t.Errorf("%s was acceptable", name)
		}
	}
}

func TestARouteTestNeedsTheOwnersFeePolicyAndALetterDoesNot(t *testing.T) {
	h := newHomeFixture()
	s := &Server{deps: h.deps}
	route := cube.BusinessAction{PriceTest: &cube.PriceTestCard{Mode: program.PriceTestRoute}}
	letter := cube.BusinessAction{PriceTest: &cube.PriceTestCard{Mode: program.PriceTestLetter}}
	if why, err := s.feeGate(context.Background(), "nyc_yellow", route); err != nil || why != program.NoFeePolicy {
		t.Fatalf("route with no policy %q %v", why, err)
	}
	if why, err := s.feeGate(context.Background(), "nyc_yellow", letter); err != nil || why != "" {
		t.Fatalf("letter %q %v", why, err)
	}
	if err := store.NewPolicies(h.blobs).PutPeakFee(context.Background(), "nyc_yellow", []byte(`{"zones":["161"],"hours":[17],"amount":2.5,"currency":"USD"}`), fixedNow); err != nil {
		t.Fatal(err)
	}
	if why, err := s.feeGate(context.Background(), "nyc_yellow", route); err != nil || why != "" {
		t.Fatalf("route with a policy %q %v", why, err)
	}
	qs := feeQuestions("regulator")
	a := priceTestAction(qs, home.Family{}, cube.Plan{Dataset: "nyc_yellow", Shape: cube.ShapeTrip}, cube.ActSetPrice)
	if a == nil || a.PriceTest.Mode != program.PriceTestRoute || !strings.HasPrefix(a.Who, "you") {
		t.Fatalf("a regulator's own price test %+v", a)
	}
}

package writeup

import (
	"strings"
	"testing"
)

func TestALiveRankingModelsMeasuredResultCompetesForALearntSlot(t *testing.T) {
	in := &Inputs{Measured: []Measured{{Recipe: "r1", Measure: "rank", Passed: true, Link: "/data/f/recipes/r1",
		Ranked: &Ranked{Title: "Buyers who order again in 90 days", AUC: 0.7918, RuleAUC: 0.7222}}}}
	facts := measuredFacts(in)
	if len(facts) != 1 || facts[0].Score != measuredScore || facts[0].Strength != StrengthModel {
		t.Fatalf("%+v", facts)
	}
	if !strings.Contains(facts[0].Text, "orders 79 of 100 pairs right, against 72 for CEAP's rule") || !strings.Contains(facts[0].Text, "Buyers who order again in 90 days") {
		t.Fatalf("%q", facts[0].Text)
	}
	c := newComposition(&Inputs{Family: "f"}, writtenAt)
	if kept := c.keep(facts, "c"); len(kept) != 1 {
		t.Fatalf("the measured line fails its own checks: %+v", c.rec.Dropped)
	}
}

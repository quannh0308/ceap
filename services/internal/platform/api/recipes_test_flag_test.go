package api

import "testing"

func TestLaneAndFixtureRecipesReadAsTestAndTheProofRecipesDoNot(t *testing.T) {
	tests := map[string]string{"s50t-nyc-forecast": "Lane T: busy zone-hours, train check", "s50-fixture": "Fixture buyers who order again",
		"s50s2-failing-route": "Busy zone-hours in the next 7 days", "push-lane": "Lane R: one event at a time", "fx": "Fixture rows"}
	for id, title := range tests {
		if !isTestRecipe(id, title) {
			t.Errorf("%s %q is not read as a test recipe", id, title)
		}
	}
	proofs := map[string]string{"nyc-yellow-busy-zone-hours": "Busy zone-hours in the next 7 days",
		"nyc-yellow-slow-zone-hours": "Slowest zone-hours a day, with at least 50 rides", "retail-repeat-buyers": "Buyers who order again in 90 days"}
	for id, title := range proofs {
		if isTestRecipe(id, title) {
			t.Errorf("proof recipe %s is read as a test recipe", id)
		}
	}
}

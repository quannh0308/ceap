package domain

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func results(rs ...string) []CheckResult {
	out := make([]CheckResult, len(rs))
	for i, r := range rs {
		out[i] = CheckResult{Result: r}
	}
	return out
}

func TestStateRow1AnyInForceIsAlreadyInForce(t *testing.T) {
	if got := DataState(results(ResultSaysNothing, ResultInForce, ResultSaysNothing)); got != DataInForce {
		t.Fatal(got)
	}
	if got := DataState(results(ResultAgainst, ResultInForce)); got != DataInForce {
		t.Fatal("row 1 wins over row 2:", got)
	}
}

func TestStateRow2OneAgainstSpeaksAgainstIt(t *testing.T) {
	if got := DataState(results(ResultAgainst, ResultAgrees)); got != DataAgainst {
		t.Fatal(got)
	}
}

func TestStateRow3OneAgreesAgrees(t *testing.T) {
	if got := DataState(results(ResultAgrees, ResultSaysNothing)); got != DataAgrees {
		t.Fatal(got)
	}
}

func TestStateRow4NothingFailedOrNoChecksIsNotChecked(t *testing.T) {
	for _, rs := range [][]CheckResult{results(ResultSaysNothing), results(ResultFailed, ResultSaysNothing), nil} {
		if got := DataState(rs); got != DataNotChecked {
			t.Fatal(got)
		}
	}
}

func TestWhoSetsIt(t *testing.T) {
	taxi, _ := playbook.Find("city_taxi")
	card, _ := playbook.Find("card_payments")
	operator, _ := cube.PickRole(cube.ShapeTrip, "operator", cube.RolesShape)
	regulator, _ := cube.PickRole(cube.ShapeTrip, "regulator", cube.RolesShape)
	risk, _ := cube.PickRole(cube.ShapeTransaction, "risk_lead", cube.RolesShape)
	for name, c := range map[string]struct {
		d     playbook.Domain
		p     int
		place string
		role  cube.Role
		want  string
		why   string
	}{
		"NYC peak pricing":        {taxi, 0, "New York", operator, SetterNotYou, WhyPriceSetter},
		"peak pricing, no place":  {taxi, 0, "", regulator, SetterYou, ""},
		"peak pricing, operator":  {taxi, 0, "", operator, SetterNotYou, WhyRole},
		"card step-up, risk lead": {card, 0, "", risk, SetterYou, ""},
		"role without ask":        {taxi, 2, "New York", regulator, SetterNotYou, WhyRole},
		"operator holds ask":      {taxi, 2, "New York", operator, SetterYou, ""},
	} {
		got, _, why := WhoSets(&c.d, &c.d.Practices[c.p], c.place, c.role)
		if got != c.want || why != c.why {
			t.Errorf("%s: %s %s, want %s %s", name, got, why, c.want, c.why)
		}
	}
}

func TestRulesOnTheirEdges(t *testing.T) {
	for name, c := range map[string]struct {
		rule string
		e    Evidence
		want string
	}{
		"one hour says nothing":    {"peak_minute_price", Evidence{Groups: []askceap.Group{{Keys: []string{"1"}}}}, ResultSaysNothing},
		"peak minute price agrees": {"peak_minute_price", Evidence{Groups: groups(map[string][2]float64{"8": {100, 1.5}, "3": {10, 1.0}})}, ResultAgrees},
		"charge in part of months": {"in_force_all_months", Evidence{Numbers: map[string]float64{"in_force": 70, "months": 72}}, ResultSaysNothing},
		"no months":                {"in_force_all_months", Evidence{Numbers: map[string]float64{}}, ResultSaysNothing},
		"peak-only rise":           {"change_is_peak_only", Evidence{Numbers: map[string]float64{"peak_only": 1, "step": 12}}, ResultAgrees},
		"hours of like speed":      {"slow_hours_stand_out", Evidence{Numbers: map[string]float64{"v_0": 20, "v_other": 25}}, ResultSaysNothing},
		"few events":               {"top_rate_stands_out", Evidence{Numbers: map[string]float64{"rate_0": 5, "rate_1": 1, "events_0": 3}}, ResultSaysNothing},
		"close rates":              {"top_rate_stands_out", Evidence{Numbers: map[string]float64{"rate_0": 2, "rate_1": 1, "events_0": 30}}, ResultSaysNothing},
		"only one rate":            {"top_rate_stands_out", Evidence{Numbers: map[string]float64{"rate_0": 2, "events_0": 30}}, ResultAgrees},
		"smallest band riskiest":   {"riskiest_band_is_largest", Evidence{Numbers: map[string]float64{"label_0_1": 10, "label_1_1": 1000, "label_2_1": 100}}, ResultAgainst},
		"middle band riskiest":     {"riskiest_band_is_largest", Evidence{Numbers: map[string]float64{"label_0_1": 100, "label_1_1": 1000, "label_2_1": 10}}, ResultSaysNothing},
		"one band":                 {"riskiest_band_is_largest", Evidence{Numbers: map[string]float64{"label_0_1": 100}}, ResultSaysNothing},
		"spread warnings":          {"one_template_holds_most", Evidence{Numbers: map[string]float64{"of_level": 30}}, ResultSaysNothing},
	} {
		if got, _ := Rules[c.rule].Read(c.e); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

func groups(byHour map[string][2]float64) []askceap.Group {
	var out []askceap.Group
	for h, v := range byHour {
		out = append(out, askceap.Group{Keys: []string{h}, Values: map[string]float64{"rides": v[0], "fare_per_minute": v[1]}})
	}
	return out
}

func TestAnEstimatedAnswerSaysNothingUnlessItIsThePracticeChange(t *testing.T) {
	chk := playbook.Check{ID: "c", Question: "rate_type", Rule: "top_rate_stands_out"}
	a := []Answer{{ID: "rate_type", Strength: cube.StrengthEstimated, Numbers: map[string]float64{"rate_0": 9, "rate_1": 1, "events_0": 99}}}
	if r := answerCheck(a, chk, Rules[chk.Rule]); r.Result != ResultSaysNothing {
		t.Fatalf("estimated %+v", r)
	}
	a[0].Strength = cube.StrengthObserved
	if r := answerCheck(a, chk, Rules[chk.Rule]); r.Result != ResultAgrees {
		t.Fatalf("observed %+v", r)
	}
	change := playbook.Check{ID: "c", Question: "change_*", Rule: "change_is_peak_only"}
	two := []Answer{{ID: "change_a", Strength: cube.StrengthEstimated, Numbers: map[string]float64{"step": 5}},
		{ID: "change_b", Strength: cube.StrengthEstimated, Numbers: map[string]float64{"step": 5, "peak_only": 1}}}
	if r := answerCheck(two, change, Rules[change.Rule]); r.Result != ResultAgrees {
		t.Fatalf("the strongest match wins: %+v", r)
	}
	if r := answerCheck(nil, change, Rules[change.Rule]); r.Result != ResultFailed {
		t.Fatalf("no answer %+v", r)
	}
}

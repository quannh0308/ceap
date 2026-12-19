package program

import (
	"errors"
	"strings"
	"testing"
)

func letterTest() PriceTestPlan {
	return PriceTestPlan{Dataset: "nyc_yellow", Place: "pu_location_id", PlanID: "set_price", Mode: PriceTestLetter,
		Practice: "peak_pricing", PracticeLever: LeverSetPrice, Setter: "NYC Taxi and Limousine Commission",
		Change: "a peak-hour fee on weekdays", Treated: []string{"161", "237"}, Held: []string{"162", "236"}, Hours: []int{16, 17, 18, 19},
		Power:      PowerCheck{Passed: true, MDEPct: 3.1, Weeks: 4, Text: "With 2 pairs over 4 weeks the test can see a 3.1% change in rides."},
		Evidence:   []Evidence{{ID: "change_fare_per_mile_2012-09", Text: "The 2012 fare rise came with no change in rides larger than 10.2%", Strength: "estimated_from_change"}},
		AcceptedBy: "owner@example.com"}
}

func TestAPriceTestLetterIsAValidProgramThatNeedsNoFeePolicy(t *testing.T) {
	b, err := PriceTestBundle(letterTest())
	if err != nil {
		t.Fatal(err)
	}
	parsed := peakValid(t, b)
	a := parsed.Spec.Actions[0]
	if a.Kind != KindPriceTest || a.Mode != PriceTestLetter || a.Arguments["setter"] != "NYC Taxi and Limousine Commission" || a.Arguments["hours"] != "16,17,18,19" {
		t.Fatalf("action %+v", a)
	}
	if parsed.Spec.Holdout != MaxHoldout || parsed.Spec.Approve != "every_run" || parsed.Spec.Outcome == nil {
		t.Fatalf("spec %+v", parsed.Spec)
	}
	if problems := CheckPriceTestAction("actions[0]", a); len(problems) > 0 {
		t.Fatalf("check %+v", problems)
	}
	letter, err := RenderLetter(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"To: NYC Taxi and Limousine Commission", "zones 161, 237 at 16:00, 17:00, 18:00, 19:00", "- 161, 162\n- 237, 236",
		"Power check: With 2 pairs over 4 weeks", "- The 2012 fare rise came with no change in rides larger than 10.2% (estimated from a change).", EffectUntilRead} {
		if !strings.Contains(letter, want) {
			t.Errorf("the letter lacks %q:\n%s", want, letter)
		}
	}
}

func TestAPriceTestRouteNeedsAFeePolicy(t *testing.T) {
	p := letterTest()
	p.Mode, p.Setter = PriceTestRoute, ""
	if _, err := PriceTestBundle(p); !errors.Is(err, ErrNoFeePolicy) {
		t.Fatalf("a route test with no fee policy: %v", err)
	}
	p.FeePolicy, p.Message = true, "A peak fee applies from 16:00 to 20:00."
	b, err := PriceTestBundle(p)
	if err != nil {
		t.Fatalf("a route test under a fee policy: %v", err)
	}
	a := peakValid(t, b).Spec.Actions[0]
	if a.Mode != PriceTestRoute || CheckPriceTestAction("a", a) != nil {
		t.Fatalf("action %+v", a)
	}
	if _, err := RenderLetter(a); err == nil {
		t.Fatal("a route test rendered a letter")
	}
}

func TestEveryPriceTestGateRefusesItsMiss(t *testing.T) {
	cases := map[string]func(*PriceTestPlan){
		"an unknown mode":           func(p *PriceTestPlan) { p.Mode = "email" },
		"a letter with no setter":   func(p *PriceTestPlan) { p.Setter = "" },
		"no set_price practice":     func(p *PriceTestPlan) { p.PracticeLever = "move" },
		"no practice":               func(p *PriceTestPlan) { p.Practice = "" },
		"no pairs":                  func(p *PriceTestPlan) { p.Treated, p.Held = nil, nil },
		"a failed power check":      func(p *PriceTestPlan) { p.Power.Passed = false },
		"no evidence":               func(p *PriceTestPlan) { p.Evidence = nil },
		"evidence with no label":    func(p *PriceTestPlan) { p.Evidence[0].Strength = "" },
		"no Accept":                 func(p *PriceTestPlan) { p.AcceptedBy = "" },
		"no change":                 func(p *PriceTestPlan) { p.Change = "" },
		"a fee word to riders":      func(p *PriceTestPlan) { p.Message = "Prices rise at 17:00." },
		"an effect claim to riders": func(p *PriceTestPlan) { p.Message = "This test will cut your wait." },
		"a place not a column":      func(p *PriceTestPlan) { p.Place = "a b" },
	}
	for name, change := range cases {
		p := letterTest()
		change(&p)
		if _, err := PriceTestBundle(p); err == nil {
			t.Errorf("%s passed", name)
		}
	}
}

func TestCheckPriceTestActionNamesWhatAProgramMisses(t *testing.T) {
	if problems := CheckPriceTestAction("a", Action{Kind: KindPriceTest, Mode: "push"}); len(problems) != 1 || problems[0].Path != "a.mode" {
		t.Fatalf("mode %+v", problems)
	}
	problems := CheckPriceTestAction("a", Action{Kind: KindPriceTest, Mode: PriceTestLetter})
	if len(problems) != 8 || problems[7].Path != "a.arguments.setter" {
		t.Fatalf("empty letter %+v", problems)
	}
	b, err := PriceTestBundle(letterTest())
	if err != nil {
		t.Fatal(err)
	}
	a := b.Spec.Actions[0]
	a.Arguments["power"], a.Arguments["evidence"], a.Arguments["message"] = `{"passed":false}`, `[{"text":"x"}]`, "A surcharge applies."
	if problems := CheckPriceTestAction("a", a); len(problems) != 3 {
		t.Fatalf("bad power, evidence and message %+v", problems)
	}
}

func TestTheFeeWordCheckCoversPriceFeeAndSurchargeWords(t *testing.T) {
	for _, text := range []string{"Fares are higher now.", "A FEE applies.", "Surge pricing is on.", "Prices rise.", "an extra charge"} {
		if CheckRiderText(text, false) == nil {
			t.Errorf("%q passed with no fee policy", text)
		}
		if CheckRiderText(text, true) != nil {
			t.Errorf("%q refused under a fee policy", text)
		}
	}
	for _, text := range []string{"How was your ride from Midtown Center?", "Heavy traffic expected around 17:00. Leave earlier.", "Feel free to answer."} {
		if err := CheckRiderText(text, false); err != nil {
			t.Errorf("%q: %v", text, err)
		}
	}
}

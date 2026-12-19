package program

import (
	"strings"
	"testing"
)

func placeAsk() PlaceAskPlan {
	return PlaceAskPlan{Dataset: "nyc_yellow", Place: "pu_location_id", PlanID: "ap-1", Message: "How was your ride from Midtown Center?",
		Treated: []string{"161", "237"}, Held: []string{"162", "236"}, Hours: []int{17, 18}, ExpectedRides: 12345.4}
}

func TestAnAskByPlaceAndHourIsAValidProgramWithItsPairsFixed(t *testing.T) {
	b, err := PlaceAskBundle(placeAsk())
	if err != nil {
		t.Fatal(err)
	}
	parsed := peakValid(t, b)
	a := parsed.Spec.Actions[0]
	if !IsPlaceAsk(a) || !HasPlaceAsk(parsed.Spec) || a.Arguments["zones"] != "161,237" || a.Arguments["held"] != "162,236" || a.Arguments["hours"] != "17,18" {
		t.Fatalf("action %+v", a)
	}
	if a.Arguments["audience"] != "about 12,345 rides expected, not people reached" {
		t.Fatalf("audience %q", a.Arguments["audience"])
	}
	if parsed.Spec.Holdout != MaxHoldout || parsed.Spec.Success != "answered" || parsed.Spec.Approve != "every_run" || parsed.Spec.Schedule != ScheduleManual {
		t.Fatalf("spec %+v", parsed.Spec)
	}
	if !strings.Contains(b.GapsSQL, "WHEN zone IN ('161', '237') THEN 'pair_treated' ELSE 'pair_held'") || !strings.Contains(b.GapsSQL, "'17,18'") {
		t.Fatalf("gaps %s", b.GapsSQL)
	}
	if problems := CheckPlaceAsk("actions[0]", a); len(problems) > 0 {
		t.Fatalf("check %+v", problems)
	}
}

func TestAnAskByPlaceAndHourRefusesWhatItCannotHoldOutOrSay(t *testing.T) {
	cases := map[string]func(*PlaceAskPlan){
		"no held-out zone":     func(p *PlaceAskPlan) { p.Held = p.Held[:1] },
		"a zone in both arms":  func(p *PlaceAskPlan) { p.Held = []string{"161", "236"} },
		"not a zone id":        func(p *PlaceAskPlan) { p.Treated[0] = "1; DROP" },
		"an hour of 24":        func(p *PlaceAskPlan) { p.Hours = []int{24} },
		"no hour":              func(p *PlaceAskPlan) { p.Hours = nil },
		"no message":           func(p *PlaceAskPlan) { p.Message = " " },
		"a fee word":           func(p *PlaceAskPlan) { p.Message = "Rate your ride. A surcharge applies at 17:00." },
		"an effect claim":      func(p *PlaceAskPlan) { p.Message = "Answering will cut your wait." },
		"a place not a column": func(p *PlaceAskPlan) { p.Place = "x`; drop" },
		"no plan id":           func(p *PlaceAskPlan) { p.PlanID = "" },
	}
	for name, change := range cases {
		p := placeAsk()
		change(&p)
		if _, err := PlaceAskBundle(p); err == nil {
			t.Errorf("%s passed", name)
		}
	}
	p := placeAsk()
	p.Message, p.FeePolicy = "Rate your ride. The peak fee applies.", true
	if _, err := PlaceAskBundle(p); err != nil {
		t.Fatalf("a fee word under the owner's fee policy was refused: %v", err)
	}
}

func TestCheckPlaceAskNamesEachMissingArgumentAndAFeeWord(t *testing.T) {
	problems := CheckPlaceAsk("actions[0]", Action{Kind: "ask", Mode: AskModePlaceHour})
	if len(problems) != 4 || problems[0].Path != "actions[0].arguments.zones" {
		t.Fatalf("problems %+v", problems)
	}
	a := Action{Kind: "ask", Mode: AskModePlaceHour, Arguments: map[string]string{"zones": "1", "held": "1", "hours": "x", "message": "Prices rise at 17:00"}}
	problems = CheckPlaceAsk("p", a)
	if len(problems) != 2 || !strings.Contains(problems[0].Message, "not a number") || problems[1].Path != "p.arguments.message" {
		t.Fatalf("problems %+v", problems)
	}
	a.Arguments["hours"] = "17"
	if problems = CheckPlaceAsk("p", a); len(problems) != 2 || !strings.Contains(problems[0].Message, "two different zone ids") {
		t.Fatalf("problems %+v", problems)
	}
}

func TestAudienceCountsRidesNeverPeople(t *testing.T) {
	for rides, want := range map[float64]string{0: "no rides expected in these zone-hours", 999.6: "about 1,000 rides expected, not people reached",
		1234567: "about 1,234,567 rides expected, not people reached", -3: "no rides expected in these zone-hours"} {
		if got := AudienceText(rides); got != want {
			t.Errorf("%v: %q", rides, got)
		}
	}
}

func TestAnswersPerMessageDeliveredComeFromTheRouteCounts(t *testing.T) {
	r, err := ReadAnswers(400, 50)
	if err != nil || r.Rate != 0.125 || r.Text != "12.5 answers per 100 messages delivered (50 of 400, from your route's own counts)." {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := ReadAnswers(0, 0); err != nil || r.Text != NoAnswersYet || r.Rate != 0 {
		t.Fatalf("none delivered %+v %v", r, err)
	}
	for _, c := range [][2]int{{10, 11}, {-1, 0}, {5, -1}} {
		if _, err := ReadAnswers(c[0], c[1]); err == nil {
			t.Errorf("%v passed", c)
		}
	}
}

package cube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type devMonth struct {
	Month                        string
	Rows, Fare, Miles, Surcharge float64
}

// devMonths are the month cells of the dev taxi cube, read on 2026-12-18.
func devMonths(t *testing.T) []devMonth {
	t.Helper()
	raw, err := os.ReadFile("testdata/nyc_yellow_months.json")
	if err != nil {
		t.Fatal(err)
	}
	var out []devMonth
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func devSeries(t *testing.T, value func(devMonth) float64) Series {
	s := Series{V: map[string]float64{}}
	for _, m := range devMonths(t) {
		s.Months = append(s.Months, m.Month)
		s.V[m.Month] = value(m)
	}
	return s
}

func TestTheDevFareChangeIsFoundAndRidesMoveInsideTheBand(t *testing.T) {
	steps := FindSteps(devSeries(t, func(m devMonth) float64 { return m.Fare / m.Miles }))
	if len(steps) != 1 || steps[0].Month != "2012-09" {
		t.Fatalf("steps %+v", steps)
	}
	if got := round(100*(steps[0].After/steps[0].Before-1), 1); got != 18.1 {
		t.Fatalf("fare per mile step %v%%, want +18.1%%", got)
	}
	e, ok := TestChange(devSeries(t, func(m devMonth) float64 { return m.Rows }), "2012-09")
	if !ok || e.Reading != ReadInside || e.Band.Months != 8 || e.Band.Bound() != 10.2 {
		t.Fatalf("effect %+v", e)
	}
}

func TestTheDevSurchargeStartCannotBeSeparatedFromTheTrend(t *testing.T) {
	start, ok := FindStart(devSeries(t, func(m devMonth) float64 { return m.Surcharge / m.Rows }))
	if !ok || start.Month != "2015-01" {
		t.Fatalf("start %+v", start)
	}
	e, ok := TestChange(devSeries(t, func(m devMonth) float64 { return m.Rows }), "2015-01")
	if !ok || e.Reading != ReadTrend || e.PostPct >= e.Band.LowPct {
		t.Fatalf("effect %+v", e)
	}
}

func TestAChangeWithTooFewMonthsBeforeIsNotTested(t *testing.T) {
	if _, ok := TestChange(devSeries(t, func(m devMonth) float64 { return m.Rows }), "2011-06"); ok {
		t.Fatal("2011-06 has no year before it in the data")
	}
}

func TestGroundingRefusesANumberTheAnswerDoesNotHold(t *testing.T) {
	n := map[string]float64{"a": 1655, "b": 42.71, "c": -10.2}
	if err := Grounded("Month-to-month 42.71% (1,655 of them), band -10.2%.", n); err != nil {
		t.Fatal(err)
	}
	if Grounded("about 43% of them", n) == nil {
		t.Fatal("43 is not a number of the answer")
	}
	if Grounded("42.7% of them", n) == nil {
		t.Fatal("a rounded 42.71 is not a stored number")
	}
}

func TestARoleActsOnItsOwnLeverAndNotOnTheRegulators(t *testing.T) {
	op, pick := PickRole(ShapeTrip, "", RolesShape)
	if op.ID != "operator" || pick != RoleOffered || len(Roles(ShapeTrip, RolesShape)) != 3 {
		t.Fatalf("role %+v %s", op, pick)
	}
	if a, why := op.can(ShapeTrip, ActSetPrice); a != 0.3 || !strings.Contains(why, "regulator") {
		t.Fatalf("an operator cannot set fares: %v %s", a, why)
	}
	reg, pick := PickRole(ShapeTrip, "regulator", RolesShape)
	if a, _ := reg.can(ShapeTrip, ActSetPrice); a != 1 || pick != RolePicked {
		t.Fatal("the regulator sets fares")
	}
	if a, _ := reg.can(ShapeTrip, ""); a != 0 {
		t.Fatal("nobody acts on a lever that is not there")
	}
}

// engineCube answers the engine's cube reads with the dev taxi months, an hour grain with a weekday-only
// surcharge at 16 to 19, a place grain and a base grain where that surcharge is in force every month.
func engineCube(t *testing.T) *fakeCube {
	var month []readout.Row
	for _, m := range devMonths(t) {
		r := fmt.Sprint(m.Rows)
		month = append(month, readout.Row{m.Month, r, r, "0", "0", "0", fmt.Sprint(m.Miles), fmt.Sprint(m.Fare), fmt.Sprint(m.Miles * 240), fmt.Sprint(m.Fare * 0.1), fmt.Sprint(m.Surcharge), "0"})
	}
	var hours []readout.Row
	for _, day := range []string{"weekday", "weekend"} {
		for h := range 24 {
			extra := "0"
			if day == "weekday" && h >= 16 && h <= 19 {
				extra = "9000"
			}
			miles := fmt.Sprint(20000 + 1000*h)
			hours = append(hours, readout.Row{fmt.Sprint(h), day, "10000", "10000", "0", "0", "0", miles, "40000", "7200000", "3000", "0", extra})
		}
	}
	var places []readout.Row
	for z := range 20 {
		rides := fmt.Sprint(300_000 - z*1000)
		places = append(places, readout.Row{fmt.Sprint(100 + z), "weekday", "day", rides, rides, "0", "0", "0", fmt.Sprint(8000 + z*500), "40000", "3600000", "4000", "0", "0"},
			readout.Row{fmt.Sprint(100 + z), "weekday", "night", "5000", "5000", "0", "0", "0", "20000", "40000", "3600000", "4000", "0", "0"})
	}
	var base []readout.Row
	for _, m := range devMonths(t) {
		base = append(base, readout.Row{m.Month, "40000", "36000"})
	}
	var filled []readout.Row
	for _, m := range devMonths(t) {
		filled = append(filled, readout.Row{m.Month, "1000", "0"})
	}
	return &fakeCube{answers: []answer{
		{[]string{"sum(IF(place = ''"}, filled},
		{[]string{"grain = 'base'", "hour IN (16, 17, 18, 19)"}, base},
		{[]string{"grain = 'month'"}, month},
		{[]string{"grain = 'hour_day'"}, hours},
		{[]string{"grain = 'place_band'"}, places},
	}}
}

func enginePlan() Plan {
	p := tripPlan()
	p.Amount, p.Distance = "fare_amount", "trip_distance"
	p.Measures = []string{"trip_distance", "fare_amount", "_duration", "_fpm", "tip_amount"}
	p.Positive = []string{"improvement_surcharge", "extra"}
	return p
}

func askTaxi(t *testing.T, role string) Questions {
	t.Helper()
	qs, err := Engine(context.Background(), engineCube(t), Ask{Plan: enginePlan(), State: State{Rows: 962_681_221, At: "x"}, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	return qs
}

func asked(t *testing.T, qs Questions, id string) Asked {
	t.Helper()
	i := slices.IndexFunc(qs.Asked, func(a Asked) bool { return a.Question.ID == id })
	if i < 0 {
		var ids []string
		for i := range qs.Asked {
			ids = append(ids, qs.Asked[i].Question.ID)
		}
		t.Fatalf("no question %s in %v", id, ids)
	}
	return qs.Asked[i]
}

func checkAsked(t *testing.T, qs Questions) {
	t.Helper()
	for i := range qs.Asked {
		a := &qs.Asked[i]
		q := &a.Question
		if q.Rank != i+1 || (i > 0 && q.Score > qs.Asked[i-1].Question.Score) {
			t.Errorf("%s is out of rank", q.ID)
		}
		if err := errors.Join(Grounded(a.Answer.Text, a.Answer.Numbers), CheckWording(a.Answer.Text, false)); err != nil {
			t.Errorf("%s: %v in %q", q.ID, err, a.Answer.Text)
		}
		if q.Why[0] == "" || q.Why[1] == "" || q.Why[2] == "" || (len(a.Answer.SQL) == 0 && q.Method != MethodModel && q.Readiness != NeedsEnrichment) || a.Answer.Strength == "" || a.Answer.Strength == StrengthProven {
			t.Errorf("%s lacks a reason, SQL or a strength no test proved: %+v", q.ID, a)
		}
	}
}

func TestTheTaxiEngineAsksRankedQuestionsWhoseEveryNumberIsInTheAnswer(t *testing.T) {
	qs := askTaxi(t, "")
	if qs.Role != "operator" || qs.Goals[0] != "more rides per hour" || len(qs.Cannot) < 2 {
		t.Fatalf("role %s goals %v cannot %v", qs.Role, qs.Goals, qs.Cannot)
	}
	checkAsked(t, qs)
}

func TestTheTaxiChangesReadAsTheSpecSays(t *testing.T) {
	qs := askTaxi(t, "")
	fare := asked(t, qs, "change_fare_per_mile_2012-09")
	if !strings.Contains(fare.Answer.Text, "No change in rides larger than 10.2% found") || fare.Answer.Strength != StrengthEstimated {
		t.Fatalf("fare change: %+v", fare.Answer)
	}
	if !slices.ContainsFunc(fare.Answer.Limits, func(l string) bool { return strings.Contains(l, "Fixed vehicle supply") }) {
		t.Fatal("a fare rise lists fixed supply as a confounder")
	}
	surcharge := asked(t, qs, "change_improvement_surcharge_2015-01")
	if !strings.Contains(surcharge.Answer.Text, "cannot separate") {
		t.Fatalf("surcharge: %s", surcharge.Answer.Text)
	}
	fee := asked(t, qs, "peak_fee_extra")
	if fee.Question.Readiness != NeedsTest || fee.Question.Actionability != 0.3 || !strings.Contains(fee.Answer.Text, "in force the whole range") ||
		!strings.Contains(fee.Answer.Text, "Effect unknown, needs a test") || fee.Question.Test == nil {
		t.Fatalf("peak fee: %+v", fee)
	}
	if !strings.Contains(fee.Question.Text, "16:00 to 19:59") {
		t.Fatalf("peak hours: %s", fee.Question.Text)
	}
	if slow := asked(t, qs, "place_speed"); !strings.Contains(slow.Answer.Text, "zone 100 at 8.0 mph") || !strings.Contains(slow.Answer.Text, "at night") {
		t.Fatalf("slowest zones: %s", slow.Answer.Text)
	}
}

func TestTheRegulatorRanksTheFeeQuestionHigherThanTheOperator(t *testing.T) {
	op, reg := askTaxi(t, ""), askTaxi(t, "regulator")
	if asked(t, reg, "peak_fee_extra").Question.Rank >= asked(t, op, "peak_fee_extra").Question.Rank {
		t.Fatal("the fee is the regulator's lever")
	}
	if asked(t, reg, "peak_fee_extra").Question.Actionability != 1 {
		t.Fatal("the regulator can act on fees")
	}
}

func TestAnEngineRunStopsAtItsCap(t *testing.T) {
	m := &meter{q: engineCube(t), cap: 0}
	if _, err := m.RunQuery(context.Background(), "SELECT 1", nil); !errors.Is(err, ErrOverCap) {
		t.Fatalf("err %v", err)
	}
}

type fakeConverse struct{ reply string }

func (f fakeConverse) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	text := in.Messages[0].Content[0].(*types.ContentBlockMemberText).Value
	if strings.Contains(text, "SELECT") || strings.Contains(text, "tpep_") {
		return nil, fmt.Errorf("the model saw SQL or a raw column value")
	}
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: f.reply}}}}}, nil
}

func TestAPhrasingThatStatesACauseOrANewNumberKeepsTheTemplateWords(t *testing.T) {
	for _, reply := range []string{
		`{"question": "Why are hours slow?", "answer": "Traffic causes slow trips."}`,
		`{"question": "Which hours are slow?", "answer": "About 77% of rides are slow."}`,
		`{"question": "Did rides change?", "answer": "Rides fell 3.7%, a significant drop."}`,
		`{"question": "Did rides change?", "answer": "Rides fell 3.7% against a year earlier."}`,
	} {
		qs := askTaxi(t, "")
		before := qs.Asked[0].Answer.Text
		Phrase(context.Background(), fakeConverse{reply: reply}, "m", &qs)
		if qs.Asked[0].Answer.Text != before || qs.Asked[0].Answer.Phrased || qs.ModelUsed {
			t.Fatalf("kept %q", qs.Asked[0].Answer.Text)
		}
	}
}

func TestAGroundedPhrasingReplacesTheTemplateWords(t *testing.T) {
	qs := askTaxi(t, "")
	i := slices.IndexFunc(qs.Asked, func(a Asked) bool { return a.Question.ID == "change_fare_per_mile_2012-09" })
	reply := `{"question": "Did the 2012-09 fare change move rides?", "answer": "No change in rides larger than 10.2% found."}`
	one := Questions{Role: qs.Role, Goals: qs.Goals, Asked: []Asked{qs.Asked[i]}}
	Phrase(context.Background(), fakeConverse{reply: reply}, "m", &one)
	if !one.Asked[0].Answer.Phrased || one.Asked[0].Answer.Text != "No change in rides larger than 10.2% found." {
		t.Fatalf("phrased %+v", one.Asked[0].Answer)
	}
	in, _ := json.Marshal(InputOf(one, one.Asked[0]))
	if strings.Contains(string(in), "SELECT") {
		t.Fatal("the model input holds SQL")
	}
}

func TestAYesNoRateAndAPairKeepTheirTemplateWords(t *testing.T) {
	yesNo := Asked{Question: Question{Template: "customer.segment.rate", Method: MethodAggregate},
		Answer: Answer{Text: "Churn rate by online security, highest first: No 41.77% (1,461 of 3,498); Yes 14.61% (295 of 2,019)."}}
	contract := Asked{Question: Question{Template: "customer.segment.rate", Method: MethodAggregate},
		Answer: Answer{Text: "Churn rate by contract, highest first: Month-to-month 42.71% (1,655 of 3,875); One year 11.27% (166 of 1,473)."}}
	pair := Asked{Question: Question{Template: "customer.pair.events", Method: MethodAggregate}}
	if !keepsTemplate(&yesNo) || keepsTemplate(&contract) || !keepsTemplate(&pair) {
		t.Fatalf("keeps %v %v %v", keepsTemplate(&yesNo), keepsTemplate(&contract), keepsTemplate(&pair))
	}
}

func TestAPhrasingThatSaysAFallTwiceIsRefused(t *testing.T) {
	a := Answer{Strength: StrengthObserved, Numbers: map[string]float64{"rides": -0.7}, Text: "Rides -0.7% on rainy weekdays."}
	if err := CheckPhrase("Do rides change on rainy weekdays?", "On rainy weekdays rides drop by -0.7%.", a); err == nil {
		t.Fatal("a doubled sign passed")
	}
	if err := CheckPhrase("Do rides change on rainy weekdays?", "On rainy weekdays rides change by -0.7%.", a); err != nil {
		t.Fatalf("a plain change was refused: %v", err)
	}
}

func TestShopOrderLinesLeadWithTheShopOwner(t *testing.T) {
	owner, pick := PickRole(ShapeTransaction, "", RolesShop)
	if owner.ID != "shop_owner" || pick != RoleOffered || owner.Goal != "more reviews and buyers who come back" || !slices.Contains(owner.Acts, ActAsk) {
		t.Fatalf("shop default role = %+v, %s", owner, pick)
	}
	if risk, _ := PickRole(ShapeTransaction, "", RolesShape); risk.ID != "risk_lead" {
		t.Fatalf("payments default role = %s", risk.ID)
	}
	if fin, pick := PickRole(ShapeTransaction, "finance", RolesShop); fin.ID != "finance" || pick != RolePicked || len(Roles(ShapeTransaction, RolesShop)) != 3 {
		t.Fatalf("shop finance = %s, %s", fin.ID, pick)
	}
}

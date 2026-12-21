package domain

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func pick(t *testing.T, m *fakeModel, in *Input) Pick {
	t.Helper()
	b := &fakeBudget{}
	p, err := (&Picker{Model: m, Budget: b, Unit: "ops"}).PickDomain(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if m.calls > 0 && (!slices.Equal(b.kinds, []string{org.KindWriteup}) || b.settled != 0.012) {
		t.Fatalf("budget %+v", b)
	}
	return p
}

func TestEmptyMeaningsAreNotRecognisedWithNoModelCall(t *testing.T) {
	m := &fakeModel{reply: `{"domain":"card_payments"}`}
	in := &Input{Family: "card_history", Plans: []cube.Plan{{Dataset: "card_history", Shape: cube.ShapeTransaction, Amount: "amount"}}}
	p := pick(t, m, in)
	if p.Domain != NotRecognised || p.How != StateNotRecognised || p.Reason != ReasonNoMeanings || m.calls != 0 || p.ModelUsed {
		t.Fatalf("pick %+v, %d calls", p, m.calls)
	}
}

func TestNYCYellowReadsAsCityTaxiInNewYork(t *testing.T) {
	m := &fakeModel{reply: "Here: " + `{"domain":"city_taxi","columns":["tpep_pickup_datetime","pu_location_id","fare_amount","trip_distance"],"why":"metered fares by zone"}`}
	p := pick(t, m, taxiInput())
	if p.Domain != "city_taxi" || p.How != StatePicked || p.Place != "New York" || len(p.Columns) != 4 || !p.ModelUsed {
		t.Fatalf("pick %+v", p)
	}
	prompt := m.prompts[0]
	for _, want := range []string{"- city_taxi:", "- other:", "Amount=fare_amount", "fare_amount: The base fare", "Manhattan"} {
		if !strings.Contains(prompt, want) {
			t.Fatalf("prompt lacks %q:\n%s", want, prompt)
		}
	}
}

func TestColumnsBeyondTheSignalsAreDroppedNotARefusal(t *testing.T) {
	m := &fakeModel{reply: `{"domain":"city_taxi","columns":["tpep_pickup_datetime","pu_location_id","fare_amount","trip_distance","payment_type","vendor_id"]}`}
	p := pick(t, m, taxiInput())
	if p.Domain != "city_taxi" || p.How != StatePicked || len(p.Columns) != 4 || slices.Contains(p.Columns, "payment_type") {
		t.Fatalf("pick %+v", p)
	}
	p = pick(t, &fakeModel{reply: `{"domain":"city_taxi","columns":["payment_type"]}`}, taxiInput())
	if p.Domain != Other || !strings.HasPrefix(p.Reason, "the model named no city taxi trips column of the plan (it named payment_type)") || p.Columns != nil {
		t.Fatalf("no signal column %+v", p)
	}
}

func TestAForHireTableWithoutDistanceFailsTheTaxiSignals(t *testing.T) {
	in := taxiInput()
	in.Plans[0].Distance = ""
	p := pick(t, &fakeModel{reply: `{"domain":"city_taxi","columns":["fare_amount"]}`}, in)
	if p.Domain != Other || p.How != StateOther || !strings.Contains(p.Reason, "lacks the signals of city taxi trips") {
		t.Fatalf("pick %+v", p)
	}
}

func TestOlistReadFromItsOrdersRestsOnTheOrderLinesPlan(t *testing.T) {
	in := &Input{Family: "olist_orders", Main: "olist_orders", Plans: []cube.Plan{{Dataset: "olist_order_items", Shape: cube.ShapeTransaction, Time: "shipping_limit_date", Amount: "price"}},
		Meanings: map[string]string{"olist_orders.order_id": "The order.", "olist_orders.order_purchase_timestamp": "When the order was placed.", "olist_order_items.price": "Price of the item."}}
	p := pick(t, &fakeModel{reply: `{"domain":"online_shop","columns":["olist_orders.order_id","olist_orders.order_purchase_timestamp"]}`}, in)
	if p.Domain != "online_shop" || p.How != StatePicked || !slices.Equal(p.Columns, []string{"shipping_limit_date", "price"}) || p.Format != PickFormat {
		t.Fatalf("pick %+v", p)
	}
	p = pick(t, &fakeModel{reply: `{"domain":"online_shop","columns":["olist_orders.order_id","rider_email"]}`}, in)
	if p.Domain != Other || !strings.Contains(p.Reason, "named no online shop orders column") {
		t.Fatalf("an unknown column is still a refusal: %+v", p)
	}
}

func TestCardHistoryReadsAsCardPayments(t *testing.T) {
	in := &Input{Family: "card_history", Plans: []cube.Plan{{Dataset: "card_history", Shape: cube.ShapeTransaction, Time: "time", Amount: "amount", Type: "use_chip", Outcome: "is_fraud"}},
		Meanings: map[string]string{"use_chip": "How the card was used: swipe, chip or online.", "is_fraud": "Whether the payment was fraud."}}
	p := pick(t, &fakeModel{reply: `{"domain":"card_payments","columns":["card_history.use_chip","IS_FRAUD","amount","merchant_name"]}`}, in)
	if p.Domain != "card_payments" || p.How != StatePicked || len(p.Columns) != 3 {
		t.Fatalf("pick %+v", p)
	}
}

func TestFinIsOtherNotCardPayments(t *testing.T) {
	in := &Input{Family: "fin_account", Plans: []cube.Plan{{Dataset: "fin_trans", Shape: cube.ShapeTransaction, Time: "date", Amount: "amount", Type: "type"}},
		Meanings: map[string]string{"amount": "Amount of money involved in the transaction.", "type": "Type of transaction (income, expense, withdrawal)."}}
	p := pick(t, &fakeModel{reply: `{"domain":"card_payments","columns":["amount"]}`}, in)
	if p.Domain != Other || !strings.Contains(p.Reason, "card payments") {
		t.Fatalf("pick %+v", p)
	}
}

func TestSimulatedMobileMoneyNeedsTheOwnersPick(t *testing.T) {
	in := &Input{Family: "paysim_full", Plans: []cube.Plan{{Dataset: "paysim_full", Shape: cube.ShapeTransaction, Type: "type", Amount: "amount"}},
		Meanings: map[string]string{"type": "Type of the simulated mobile money transaction.", "amount": "Amount moved."}}
	p := pick(t, &fakeModel{reply: `{"domain":"mobile_money","columns":["type","amount"]}`}, in)
	if p.Domain != Other || p.Reason != ReasonSimulated {
		t.Fatalf("pick %+v", p)
	}
	in.Owner = &Choice{Domain: "mobile_money", Person: "owner@example.com"}
	m := &fakeModel{}
	p = pick(t, m, in)
	if p.Domain != "mobile_money" || p.How != StateOwner || m.calls != 0 {
		t.Fatalf("owner pick %+v", p)
	}
}

func TestTheModelCannotLeaveTheListOrThePlan(t *testing.T) {
	for reply, want := range map[string]string{
		`{"domain":"airline"}`:                                 "not a domain of the list",
		`{"domain":"other","why":"bank ledger"}`:               "no domain of the list in it: bank ledger",
		`{"domain":"city_taxi","columns":["rider_email"]}`:     "named no city taxi trips column",
		`{"domain":" city_taxi ","columns":["fare_amount"]}`:   "",
		`{"domain":"system_logs","columns":["fare_amount"]}`:   "lacks the signals of system logs",
		`{"domain":"online_shop","columns":["fare_amount"]}`:   "lacks the signals",
		`{"domain":"card_payments","columns":["fare_amount"]}`: "lacks the signals",
	} {
		p := pick(t, &fakeModel{reply: reply}, taxiInput())
		if (want == "" && p.Domain != "city_taxi") || (want != "" && !strings.Contains(p.Reason, want)) {
			t.Errorf("%s: pick %+v", reply, p)
		}
	}
}

func TestAModelFailureIsAnError(t *testing.T) {
	for _, m := range []*fakeModel{{err: errors.New("throttled")}, {reply: "no json"}, {reply: `{"domain":`}} {
		if _, err := (&Picker{Model: m}).PickDomain(context.Background(), taxiInput()); err == nil {
			t.Errorf("%+v: want an error", m)
		}
	}
	if _, err := (&Picker{}).PickDomain(context.Background(), taxiInput()); err == nil {
		t.Fatal("no model is an error")
	}
	b := &fakeBudget{refuse: true}
	if _, err := (&Picker{Model: &fakeModel{reply: "{}"}, Budget: b}).PickDomain(context.Background(), taxiInput()); err == nil {
		t.Fatal("a refused budget is an error")
	}
}

func TestPlaceComesFromCode(t *testing.T) {
	for want, in := range map[string]*Input{
		"New York":       {Lookups: []Lookup{{Values: []string{"manhattan", " Queens", "Bronx"}}}},
		"":               {Lookups: []Lookup{{Values: []string{"Manhattan", "Queens"}}}, Currencies: []string{"USD"}},
		"Czechia":        {Currencies: []string{"CZK", "CZK"}},
		"Kenya":          {Currencies: []string{"kes"}},
		"United Kingdom": {Countries: []string{"United Kingdom"}, Currencies: []string{"KES"}},
	} {
		if got := PlaceOf(in); got != want {
			t.Errorf("place %q, want %q", got, want)
		}
	}
	if got := PlaceOf(&Input{Countries: []string{"A", "B"}}); got != "" {
		t.Fatalf("two countries name no place: %q", got)
	}
}

func TestALongReasonIsClipped(t *testing.T) {
	r, err := ParseReply(`{"domain":"other","why":"` + strings.Repeat("x", 400) + `"}`)
	if err != nil || len(r.Why) != maxWhyChars {
		t.Fatalf("why %d %v", len(r.Why), err)
	}
	in := taxiInput()
	in.Meanings["note"] = strings.Repeat("y", 300)
	in.StoryLine, in.Pack = "Rides by hour.", "taxi"
	if p := Prompt(in); strings.Contains(p, strings.Repeat("y", maxMeaningChars+1)) || !strings.Contains(p, "Pack: taxi") {
		t.Fatalf("prompt %s", p)
	}
}

func TestThePromptNamesTheMainTableAndListsItsColumnsFirst(t *testing.T) {
	in := &Input{Family: "card_history", Main: "card_history",
		Plans:    []cube.Plan{{Dataset: "card_history", Shape: cube.ShapeTransaction, Amount: "amount"}, {Dataset: "card_episodes", Shape: cube.ShapeTransaction}},
		Meanings: map[string]string{"card_episodes.card": "The card of the episode.", "card_history.amount": "The payment amount.", "card_history.use_chip": "How the card was used."}}
	p := Prompt(in)
	main, amount, episode := strings.Index(p, "Main table: card_history"), strings.Index(p, "- card_history.amount"), strings.Index(p, "- card_episodes.card")
	if main < 0 || amount < 0 || episode < amount || strings.Index(p, "- card_history.use_chip") > episode {
		t.Fatalf("prompt %s", p)
	}
}

func TestThePickNamesItsFieldsInPlainWords(t *testing.T) {
	plans := []cube.Plan{{Dataset: "tlc_slice", Shape: cube.ShapeTrip, Time: "tpep_pickup_datetime", Place: "pu_location_id", Amount: "fare_amount", Distance: "trip_distance"}}
	got := fieldWords(plans, []string{"fare_amount", "tpep_pickup_datetime", "trip_distance", "pu_location_id"})
	if !slices.Equal(got, []string{"time", "place", "amount", "distance"}) {
		t.Fatalf("fields %v", got)
	}
}

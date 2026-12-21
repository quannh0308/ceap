package packs

import "testing"

func telcoPacks(t *testing.T) []Pack {
	t.Helper()
	active, err := Resolve(loadAll(t), []string{"general@1.0.0", "telco@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func ibmChurnFacts() []TableFacts {
	return []TableFacts{{Dataset: "telco_churn", Rows: 7043, Columns: []Column{
		{Name: "customerID", Role: "subscriber", Distinct: 7043}, {Name: "Contract", Role: "plan", Distinct: 3},
		{Name: "Churn", Role: "churn_flag", Distinct: 2},
	}}}
}

func datedTelcoFacts() []TableFacts {
	return []TableFacts{
		{Dataset: "telco_subscribers", Rows: 5000, Columns: []Column{
			{Name: "subscriber_id", Role: "subscriber", Distinct: 5000}, {Name: "churned", Role: "churn_flag", Distinct: 2},
			{Name: "churn_date", Role: "churn_date", Distinct: 380},
		}},
		{Dataset: "telco_network", Rows: 60000, Columns: []Column{{Name: "j_cell", Role: "cell", Distinct: 40}, {Name: "event_type", Role: "event_type", Distinct: 6}}},
		{Dataset: "telco_complaints", Rows: 900, Columns: []Column{
			{Name: "cell_id", Role: "cell", Distinct: 40}, {Name: "complaint_time", Role: "complaint_time", Distinct: 900},
		}},
	}
}

func TestTelcoChurnIsRefusedOnTheIBMTableAndNetworkComplaintNeedsEvents(t *testing.T) {
	got := byName(Outcomes(telcoPacks(t), ibmChurnFacts()))
	if a := got["churn"]; a.State != StateRefused || a.Dataset != "telco_churn" || a.Reason[:26] != "Churn is a snapshot with n" {
		t.Errorf("churn = %+v", a)
	}
	if a := got["network-complaint"]; a.State != StateMissing || a.Missing != "a network event table" {
		t.Errorf("network complaint = %+v", a)
	}
}

func TestTelcoOnTheDatedFixture(t *testing.T) {
	got := byName(Outcomes(telcoPacks(t), datedTelcoFacts()))
	if a := got["churn"]; a.State != StateMissing || a.Reason != "CEAP does not learn this on subscribers yet" {
		t.Errorf("churn = %+v", a)
	}
	if a := got["network-complaint"]; a.State != StateCanLearn || a.Dataset != "telco_network" || a.Next != "Describe a goal on cells to learn it" {
		t.Errorf("network complaint = %+v", a)
	}
}

func TestTelcoKindsLoadAndReadAsOther(t *testing.T) {
	telco := loadAll(t)["telco@1.0.0"]
	for role, kind := range map[string]string{"call_duration": "duration", "data_volume": "count", "subscriber": "person"} {
		if r, _ := telco.Role(role); r.Kind != kind {
			t.Errorf("%s kind = %q, want %s", role, r.Kind, kind)
		}
	}
	if ReadKind("duration") != "other" || ReadKind("count") != "other" || ReadKind("amount") != "amount" {
		t.Fatal("a kind the readers do not know reads as other")
	}
	bad := Pack{Name: "x", Version: "1", Roles: []Role{{Name: "a", Kind: "other"}}, Tables: []TableRole{{Name: "t"}},
		Outcomes: []Outcome{{Name: "o", Needs: []string{"t.a"}, Dated: "nope"}}}
	if err := Validate(&bad); err == nil {
		t.Fatal("an outcome dated by an unknown role must not load")
	}
}

func TestTheIBMChurnColumnsSuggestTheTelcoPack(t *testing.T) {
	cols := []string{"customer_id", "gender", "senior_citizen__h", "partner", "dependents", "tenure", "phone_service__h", "multiple_lines",
		"internet_service", "online_security", "online_backup", "device_protection", "tech_support", "streaming_tv", "streaming_movies",
		"contract", "paperless_billing", "payment_method", "monthly_charges", "total_charges", "churn"}
	s, ok := Suggest(loadAll(t), Named(cols...))
	if !ok || s.Pack != "telco@1.0.0" {
		t.Fatalf("suggestion %+v %v", s, ok)
	}
}

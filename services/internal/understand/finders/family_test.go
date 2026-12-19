package finders

import (
	"reflect"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func telcoGroup() business.Group {
	col := func(name, typ string) dataset.ColumnProfile { return dataset.ColumnProfile{Name: name, Type: typ} }
	tables := []business.Table{
		{Dataset: "telco_subscribers", Version: 1, Rows: 5000, Key: []string{"subscriber_id"}, Time: "signup_date",
			Columns: []dataset.ColumnProfile{col("subscriber_id", "string"), col("plan", "string"), col("signup_date", "timestamp"), col("churned", "bigint"), col("_ingest_day", "date")}},
		{Dataset: "telco_plans", Version: 1, Rows: 3, Key: []string{"plan"}, Columns: []dataset.ColumnProfile{col("plan", "string"), col("plan_name", "string"), col("monthly_fee", "bigint")}},
		{Dataset: "telco_sessions", Version: 1, Rows: 200000, Key: []string{"session_id"}, Time: "start_time",
			Columns: []dataset.ColumnProfile{col("session_id", "string"), col("subscriber_id", "string"), col("start_time", "timestamp"), col("data_mb", "double")}},
		{Dataset: "telco_complaints", Version: 1, Rows: 1273, Key: []string{"complaint_id"}, Columns: []dataset.ColumnProfile{col("complaint_id", "string"), col("subscriber_id", "string")}},
		{Dataset: "telco_network", Version: 1, Rows: 59572},
	}
	return business.Group{Main: "telco_subscribers", Tables: tables, Links: business.FindLinks(tables)}
}

func TestTheTelcoSubscribersAreProfiledWithTheirPlanAndTheirSessions(t *testing.T) {
	fp, ok := CustomerFamilyProfile(telcoGroup(), "telco_network", []string{"churned"})
	if !ok || fp.Dataset != "telco_subscribers" || fp.Version != 1 || fp.Rows != 5000 {
		t.Fatalf("want the subscribers profiled, got %+v %v", fp, ok)
	}
	p := fp.Plan
	if p.Kind != "customer" || p.Key != "subscriber_id" || p.Since != "signup_date" || len(p.Measures) != 0 || !reflect.DeepEqual(p.Labels, []string{"churned"}) {
		t.Fatalf("the label never becomes a measure: %+v", p)
	}
	if want := []Lookup{{Dataset: "telco_plans", On: "plan", Column: "monthly_fee", Measure: "plans_monthly_fee"}}; !reflect.DeepEqual(p.Lookups, want) {
		t.Fatalf("lookups %+v", p.Lookups)
	}
	want := map[string]Join{
		"telco_sessions":   {Dataset: "telco_sessions", Key: "subscriber_id", Measure: "sessions_per_week", Per: "week", Time: "start_time"},
		"telco_complaints": {Dataset: "telco_complaints", Key: "subscriber_id", Measure: "complaints_count", Per: "total"},
	}
	if len(p.Joins) != 2 {
		t.Fatalf("joins %+v", p.Joins)
	}
	for _, j := range p.Joins {
		if want[j.Dataset] != j {
			t.Fatalf("join %+v, want %+v", j, want[j.Dataset])
		}
	}
}

func TestAFamilyWhoseStoryIsItsMainTableNeedsNoSecondProfile(t *testing.T) {
	if _, ok := CustomerFamilyProfile(telcoGroup(), "telco_subscribers", nil); ok {
		t.Fatal("the story table is profiled by the pick itself")
	}
	g := telcoGroup()
	g.Main = "telco_plans"
	if _, ok := CustomerFamilyProfile(g, "telco_network", nil); ok {
		t.Fatal("a plan key is not a customer")
	}
	if got := measureName("x_9", "fee"); got != "m_9_fee" {
		t.Fatalf("measure %q", got)
	}
}

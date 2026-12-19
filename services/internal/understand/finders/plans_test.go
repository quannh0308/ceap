package finders

import (
	"slices"
	"strings"
	"testing"
)

func TestTaxiProfilesItsZonesWithTheCubePlanColumns(t *testing.T) {
	p := pickDev(t, "nyc_yellow")
	if p.ProfilePlan == nil || p.ProfilePlan.Kind != "zone" || p.ProfilePlan.Distance == "" || p.ProfilePlan.Amount == "" {
		t.Fatalf("zone plan: %+v", p.ProfilePlan)
	}
	if p.CubePlan.Dataset != p.Dataset {
		t.Fatalf("the change finder gets no cube plan: %+v", p.CubePlan)
	}
}

func TestCardsProfileByCardWithTheMerchantCodeAndNoLabelMeasure(t *testing.T) {
	p := pickDev(t, "card_history")
	pp := p.ProfilePlan
	if pp == nil || pp.Kind != "card" || pp.Key != p.Entity || pp.Code != "mcc" || p.Code != "mcc" {
		t.Fatalf("card plan: %+v, code %q", pp, p.Code)
	}
	if p.Label == "" || !slices.Equal(pp.Labels, []string{p.Label}) {
		t.Fatalf("labels %v, label %q", pp.Labels, p.Label)
	}
}

func TestCustomersNeverProfileTheirLabel(t *testing.T) {
	p := pickDev(t, "ibm_telco_churn")
	pp := p.ProfilePlan
	if pp == nil || pp.Kind != "customer" || pp.Key == "" {
		t.Fatalf("customer plan: %+v", pp)
	}
	if slices.Contains(pp.Measures, p.Label) || slices.Contains(pp.Measures, pp.Key) {
		t.Fatalf("measures %v hold the label %q or the key", pp.Measures, p.Label)
	}
}

func TestPaySimPayersWithOneRowGetNoEntityAnomaly(t *testing.T) {
	p := pickDev(t, "paysim_full")
	if p.EntityAnomaly || p.Profiles {
		t.Fatalf("one-row payers should not be profiled: %+v", p)
	}
	if !slices.ContainsFunc(p.Skips, func(s Skip) bool { return s.Finder == Anomalies && strings.Contains(s.Reason, "rows per") }) {
		t.Fatalf("skips %+v", p.Skips)
	}
}

package cube

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

func TestASegmentOnlyHalfAPointAboveTheBaseRateIsNoAction(t *testing.T) {
	near := []Cell{{N: map[string]float64{"rows": 1642, "outcome": 140}}, {N: map[string]float64{"rows": 3358, "outcome": 260}}}
	if got := standsOut(near, ActKeep); got != "" {
		t.Fatalf("8.5%% against 8.0%% stands out: %q", got)
	}
	far := []Cell{{N: map[string]float64{"rows": 2175, "outcome": 1037}}, {N: map[string]float64{"rows": 4868, "outcome": 832}}}
	if got := standsOut(far, ActKeep); got != ActKeep {
		t.Fatalf("47.7%% against 26.5%% must stand out: %q", got)
	}
}

func TestSubscribersWithASignupDateGetATenureFromIt(t *testing.T) {
	p, ok := LabelPlan(loadTable(t, "telco_subscribers"))
	if !ok || p.Tenure != clean.Tenure || p.TenureFrom != "signup_date" || p.TenureTo != "churn_date" {
		t.Fatalf("plan %+v", p)
	}
	if words(p.Tenure) != "tenure" || strings.Contains(words(p.Tenure), "_") {
		t.Fatalf("tenure reads %q", words(p.Tenure))
	}
}

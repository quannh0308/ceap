package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestMigratedRecipesReadWithPlainTitles(t *testing.T) {
	f := home.Family{ID: "card_history", Labels: []business.Label{{Dataset: "card_history", Column: "is_fraud"}},
		Members: []home.Member{{Table: business.Table{Dataset: "card_history"}}, {Table: business.Table{Dataset: "card_users"}}}}
	for raw, want := range map[string]string{
		"The anomalies finder on tlc_yellow": "Unusual days", "The forecast finder on weather_central_park": "Forecast",
		"taxi-tip": "Card rides that tip 20% of the fare or more", "Busy zone-hours in the next 7 days": "Busy zone-hours in the next 7 days",
	} {
		if got := plainTitle(f, raw); got != want {
			t.Errorf("%q reads %q, want %q", raw, got, want)
		}
	}
	if got := plainTitle(f, "label-card_history-is_fraud"); got == "label-card_history-is_fraud" || got == "" {
		t.Errorf("label title stays raw: %q", got)
	}
	if !inFamily(f, "card_users") || inFamily(f, "tlc_yellow") {
		t.Error("in family")
	}
}

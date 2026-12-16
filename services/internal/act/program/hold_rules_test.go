package program

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func buildHoldBundle(change func(*Action)) Bundle {
	score, hours := 0.8, 24
	hold := Action{Kind: "hold", MinScore: &score, MaxHoldHours: &hours, OnTimeout: "keep_held", OnError: "allow"}
	change(&hold)
	return Bundle{
		Spec: Spec{
			Program: "fraud-check", Dataset: "paysim", Gaps: "gaps.sql", Subject: "transaction_id",
			Choose: DefaultChoose, Holdout: 0.05, Success: "loss_vs_holdout",
			Actions:     []Action{hold},
			Arbitration: Arbitration{Priority: 90, Budget: map[string]float64{"holds_per_day": 500}},
		},
		GapsSQL: "SELECT step AS subject, 'fraud_decision' AS field FROM {{dataset}}",
	}
}

func TestValidateRulesChecksHoldSettings(t *testing.T) {
	low, high, zero, week := -0.1, 1.1, 0, 169
	tests := []struct {
		name   string
		change func(*Action)
		want   []Problem
	}{
		{"valid", func(*Action) {}, nil},
		{"release on timeout", func(a *Action) { a.OnTimeout = "release"; a.OnError = "hold" }, nil},
		{"score low", func(a *Action) { a.MinScore = &low }, []Problem{{"actions[0].min_score", "must be between 0 and 1"}}},
		{"score high", func(a *Action) { a.MinScore = &high }, []Problem{{"actions[0].min_score", "must be between 0 and 1"}}},
		{"score missing", func(a *Action) { a.MinScore = nil }, []Problem{{"actions[0].min_score", "must be between 0 and 1"}}},
		{"hours zero", func(a *Action) { a.MaxHoldHours = &zero }, []Problem{{"actions[0].max_hold_hours", "must be between 1 and 168"}}},
		{"hours high", func(a *Action) { a.MaxHoldHours = &week }, []Problem{{"actions[0].max_hold_hours", "must be between 1 and 168"}}},
		{"timeout", func(a *Action) { a.OnTimeout = "drop" }, []Problem{{"actions[0].on_timeout", "must be one of keep_held, release"}}},
		{"error", func(a *Action) { a.OnError = "" }, []Problem{{"actions[0].on_error", "must be one of allow, hold"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			problems, _ := ValidateRules(buildHoldBundle(tt.change))
			if diff := cmp.Diff(tt.want, problems); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

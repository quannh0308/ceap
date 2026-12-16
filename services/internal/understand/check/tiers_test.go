package check

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestDescribeTiers(t *testing.T) {
	f := Finding{Kind: KindValueTier, Column: "amount", Tiers: map[string]int64{"top": 251, "at_risk": 57, "dormant": 0, "new": 9}}
	tests := []struct {
		name      string
		templates []string
		want      []string
	}{
		{"not installed", nil, []string{
			"251 top customers by amount: install the customer-value app to reward them.",
			"57 at-risk customers by amount: install the customer-value app to win them back.",
		}},
		{"installed", []string{"customer-value", "customer-value-reward"}, []string{
			`251 top customers by amount: reward them with "Reward top customers", which hands the list to your campaign tool.`,
			`57 at-risk customers by amount: win them back with "Win back at-risk customers", which hands the list to your campaign tool.`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, DescribeTiers(f, tt.templates)); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestFindTiersAndCountChecks(t *testing.T) {
	all := []Finding{{Kind: "not_empty"}, {Kind: KindValueTier}, {Kind: KindValueTier, Tiers: map[string]int64{"top": 1}}}
	got, ok := FindTiers(all)
	if !ok || got.Tiers["top"] != 1 || CountChecks(all) != 1 {
		t.Fatalf("%v %v %d", got, ok, CountChecks(all))
	}
	if _, ok := FindTiers(all[:1]); ok {
		t.Fatal("found tiers in a list without them")
	}
	if tiers := ListTiers(got); len(tiers) != 5 || tiers[0].Customers != 1 || tiers[3].Template != "" {
		t.Fatalf("%v", tiers)
	}
}

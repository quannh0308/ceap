package check

import (
	"fmt"
	"slices"
	"strings"
)

const KindValueTier = "value_tier"

type Tier struct {
	Name      string
	Label     string
	Customers int64
	Template  string
	Title     string
}

type tierRule struct {
	name, label, template, title, action string
}

var tierRules = []tierRule{
	{"top", "Top customers (top 5% by spend)", "customer-value-reward", "Reward top customers", "reward them"},
	{"at_risk", "At risk (spend down by half or more)", "customer-value", "Win back at-risk customers", "win them back"},
	{"dormant", "Dormant (no payment lately)", "customer-value-dormant", "Wake up dormant customers", "wake them up"},
	{"new", "New (first payment lately)", "", "", ""},
	{"growing", "Steady or growing", "", "", ""},
}

func FindTiers(all []Finding) (Finding, bool) {
	for i := range all {
		if all[i].Kind == KindValueTier && len(all[i].Tiers) > 0 {
			return all[i], true
		}
	}
	return Finding{}, false
}

func CountChecks(all []Finding) int {
	n := 0
	for i := range all {
		if all[i].Kind != KindValueTier {
			n++
		}
	}
	return n
}

func ListTiers(f Finding) []Tier {
	out := make([]Tier, 0, len(tierRules))
	for _, r := range tierRules {
		out = append(out, Tier{Name: r.name, Label: r.label, Customers: f.Tiers[r.name], Template: r.template, Title: r.title})
	}
	return out
}

func DescribeTiers(f Finding, templates []string) []string {
	var out []string
	for _, r := range tierRules {
		n := f.Tiers[r.name]
		if r.template == "" || n == 0 {
			continue
		}
		who := fmt.Sprintf("%s %s customers by %s", formatCount(n), strings.ReplaceAll(r.name, "_", "-"), strings.ReplaceAll(f.Column, "_", " "))
		if slices.Contains(templates, r.template) {
			out = append(out, fmt.Sprintf("%s: %s with %q, which hands the list to your campaign tool.", who, r.action, r.title))
			continue
		}
		out = append(out, fmt.Sprintf("%s: install the customer-value app to %s.", who, r.action))
	}
	return out
}

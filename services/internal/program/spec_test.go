package program

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

const catalogFillYAML = `program: catalog-fill
dataset: online_retail
gaps: gaps.sql
subject: stock_code
eligibility: { exclude: [discontinued] }
actions:
  - kind: auto_fill
    method: lookup_same_key
    min_confidence: 0.9
  - kind: ask
    who: catalog_owner
    channel: webhook
choose: best_value_minus_cost
arbitration: { priority: 40, budget: { asks_per_owner_per_day: 20 } }
holdout: 0.10
success: description_present_and_correct
`

func TestParseSpecReadsTheCatalogFillExample(t *testing.T) {
	confidence := 0.9
	want := Spec{
		Program: "catalog-fill", Dataset: "online_retail", Gaps: "gaps.sql", Subject: "stock_code",
		Eligibility: Eligibility{Exclude: []string{"discontinued"}},
		Actions: []Action{
			{Kind: "auto_fill", Method: "lookup_same_key", MinConfidence: &confidence},
			{Kind: "ask", Who: "catalog_owner", Channel: "webhook"},
		},
		Choose:      "best_value_minus_cost",
		Arbitration: Arbitration{Priority: 40, Budget: map[string]float64{"asks_per_owner_per_day": 20}},
		Holdout:     0.1,
		Success:     "description_present_and_correct",
	}
	got, problems := parseSpec([]byte(catalogFillYAML))
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("spec mismatch (-want +got):\n%s", diff)
	}
}

func TestParseSpecAppliesDefaults(t *testing.T) {
	got, problems := parseSpec([]byte("program: catalog-fill\narbitration: { budget: { holds_per_day: 3 } }\nrank: { model: m }\n"))
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if got.Choose != DefaultChoose || got.Arbitration.Priority != DefaultPriority || got.Eligibility.CooldownDays != 0 {
		t.Fatalf("defaults not applied: %+v", got)
	}
	if got.Rank == nil || got.Rank.Model != "m" {
		t.Fatalf("rank = %+v", got.Rank)
	}
	zero, _ := parseSpec([]byte("arbitration: { priority: 0 }\n"))
	if zero.Arbitration.Priority != 0 {
		t.Fatalf("an explicit priority 0 became %d", zero.Arbitration.Priority)
	}
}

func TestParseSpecReportsProblems(t *testing.T) {
	tests := []struct {
		name, yaml string
		want       []Problem
	}{
		{"unknown top key", "program: x\nowner: me\n", []Problem{{"owner", "is not a known key (line 2, column 1)"}}},
		{"unknown nested keys", "actions:\n  - kind: ask\n    via: me\neligibility:\n  skip: 1\n", []Problem{
			{"actions[0].via", "is not a known key (line 3, column 5)"},
			{"eligibility.skip", "is not a known key (line 5, column 3)"},
		}},
		{"wrong type", "holdout: lots\n", []Problem{{"holdout", "cannot construct !!str `lots` into float64 (line 1, column 10)"}}},
		{"malformed", "program: x\n  bad: : y\n", []Problem{{"spec", "mapping values are not allowed in this context (line 2, column 6)"}}},
		{"not a mapping", "- a\n", []Problem{{"spec", "cannot construct !!seq into program.Spec (line 1, column 1)"}}},
		{"empty", "", []Problem{{"spec", "is empty"}}},
		{"two documents", "program: a\n---\nprogram: b\n", []Problem{{"spec", "must hold exactly one YAML document"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got := parseSpec([]byte(tt.yaml))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestParseBundleRejectsLargeFiles(t *testing.T) {
	big := []byte(strings.Repeat("a", MaxSpecBytes+1))
	_, problems := ParseBundle(big, []byte(strings.Repeat("a", MaxGapsSQLBytes+1)))
	want := []Problem{{"spec", "is larger than 64 KB"}, {"gaps", "is larger than 32 KB"}}
	if diff := cmp.Diff(want, problems); diff != "" {
		t.Fatalf("problems mismatch (-want +got):\n%s", diff)
	}
	b, problems := ParseBundle([]byte(catalogFillYAML), []byte("SELECT 1"))
	if len(problems) > 0 || b.GapsSQL != "SELECT 1" || b.Spec.Program != "catalog-fill" {
		t.Fatalf("bundle = %+v, problems %v", b, problems)
	}
}

func TestMarshalSpecWritesParseableYAML(t *testing.T) {
	spec, _ := parseSpec([]byte(catalogFillYAML))
	out, err := MarshalSpec(spec)
	if err != nil {
		t.Fatal(err)
	}
	again, problems := parseSpec(out)
	if len(problems) > 0 {
		t.Fatalf("problems = %v in\n%s", problems, out)
	}
	if diff := cmp.Diff(spec, again); diff != "" {
		t.Fatalf("round trip mismatch (-want +got):\n%s", diff)
	}
}

func TestParseSpecReadsTheOldMinGainKeyOfStoredVersions(t *testing.T) {
	for key, want := range map[string]string{"min_lift": "0.05", "min_gain_at_budget": "0.07"} {
		spec, problems := parseSpec([]byte(catalogFillYAML + "rank:\n  model: m\n  " + key + ": " + want + "\n"))
		if len(problems) > 0 || spec.Rank == nil || fmt.Sprint(spec.Rank.MinGainAtBudget) != want {
			t.Fatalf("%s: problems %v rank %+v", key, problems, spec.Rank)
		}
	}
}

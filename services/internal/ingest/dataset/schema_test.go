package dataset

import (
	"slices"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

func retailRules() RuleProposal {
	return BuildRuleProposal(retailProfile(), Sample{})
}

type mergeCase struct {
	name   string
	rules  RuleProposal
	labels llm.SchemaLabels
	ok     bool
	want   Schema
}

var mergeCases = []mergeCase{
	{
		name:  "llm answer that passes the rules",
		rules: retailRules(),
		labels: llm.SchemaLabels{
			EntityKey: []string{"stock_code", "invoice"}, TimeColumn: "invoice_date", PIIColumns: []string{"description", "ghost"},
			Meanings: map[string]string{"stock_code": "product code", "ghost": "x"}, Reasons: []string{"stock_code repeats"},
		},
		ok: true,
		want: Schema{
			Status: SchemaProposed, Source: SourceLLM, EntityKey: []string{"stock_code", "invoice"}, TimeColumn: "invoice_date",
			PIIColumns: []string{"customer_id", "description"}, Meanings: map[string]string{"stock_code": "product code"},
			Reasons: []string{"stock_code repeats"},
		},
	},
	{
		name:   "rules override a bad key and time",
		rules:  retailRules(),
		labels: llm.SchemaLabels{EntityKey: []string{"price"}, TimeColumn: "price"},
		ok:     true,
		want: Schema{
			Status: SchemaProposed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
			PIIColumns: []string{"customer_id"}, Meanings: map[string]string{},
			Reasons: []string{
				"the proposed entity key failed the key rules; used stock_code",
				"the proposed time column failed the time rules; used invoice_date",
			},
		},
	},
	{
		name:   "three key columns are too many",
		rules:  retailRules(),
		labels: llm.SchemaLabels{EntityKey: []string{"stock_code", "invoice", "country"}, TimeColumn: "invoice_date"},
		ok:     true,
		want: Schema{
			Status: SchemaProposed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
			PIIColumns: []string{"customer_id"}, Meanings: map[string]string{},
			Reasons: []string{"the proposed entity key failed the key rules; used stock_code"},
		},
	},
	{
		name:   "rules only when the llm failed",
		rules:  retailRules(),
		labels: llm.SchemaLabels{EntityKey: []string{"invoice"}, PIIColumns: []string{"description"}},
		want: Schema{
			Status: SchemaProposed, Source: SourceRules, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
			PIIColumns: []string{"customer_id"}, Meanings: map[string]string{},
		},
	},
	{
		name:  "no key candidate needs input",
		rules: BuildRuleProposal([]ColumnProfile{col("price", "double", 10, 0, 9), col("rate", "double", 10, 0, 4)}, Sample{}),
		want: Schema{
			Status: SchemaNeedsInput, Source: SourceRules, Meanings: map[string]string{}, SuggestedKey: []string{"price", "rate"},
			Reasons: []string{"no column is a key candidate; confirm a key"},
		},
	},
}

func TestMergeProposal(t *testing.T) {
	for _, tt := range mergeCases {
		t.Run(tt.name, func(t *testing.T) {
			if diff := cmp.Diff(tt.want, MergeProposal(tt.rules, tt.labels, tt.ok)); diff != "" {
				t.Fatalf("merged (-want +got):\n%s", diff)
			}
		})
	}
}

func TestMergeProposalKeepsEveryDetectorHit(t *testing.T) {
	cols := []ColumnProfile{col("email", "string", 10, 0, 10), col("code", "string", 10, 0, 10), col("notes", "string", 10, 0, 10)}
	rules := BuildRuleProposal(cols, Sample{Columns: []string{"notes"}, Rows: [][]string{{"192.168.0.1"}}})
	for _, labels := range []llm.SchemaLabels{{}, {PIIColumns: []string{"code"}}} {
		got := MergeProposal(rules, labels, true).PIIColumns
		if !slices.Contains(got, "email") || !slices.Contains(got, "notes") {
			t.Fatalf("PII = %v", got)
		}
	}
}

func confirmedRetail() Schema {
	return Schema{
		Status: SchemaConfirmed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"price": "unit price"},
		ConfirmedBy: "user-1", ConfirmedAt: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
	}
}

func TestReuseSchemaKeepsAnUnchangedSchema(t *testing.T) {
	got, changed := ReuseSchema(confirmedRetail(), retailProfile(), append(retailProfile(), col("extra", "string", 1, 0, 1)))
	want := confirmedRetail()
	want.Status, want.Source, want.ConfirmedBy, want.ConfirmedAt = SchemaProposed, SourcePrevious, "", time.Time{}
	if diff := cmp.Diff(want, got); diff != "" || changed != nil {
		t.Fatalf("reused (-want +got):\n%s changed %v", diff, changed)
	}
}

func TestReuseSchemaListsChangedColumns(t *testing.T) {
	next := retailProfile()
	next[5].Type = "string"
	next = slices.DeleteFunc(next, func(c ColumnProfile) bool { return c.Name == "invoice_date" })
	got, changed := ReuseSchema(confirmedRetail(), retailProfile(), next)
	if diff := cmp.Diff([]string{"invoice_date", "price"}, changed); diff != "" || got.Status != "" {
		t.Fatalf("changed (-want +got):\n%s schema %+v", diff, got)
	}
}

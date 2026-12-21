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

func walkSixColumns() []ColumnProfile {
	return []ColumnProfile{
		col("customer_id", "string", 7043, 0, 7043), col("customer_state", "string", 99441, 0, 27), col("customer_zip_code_prefix", "bigint", 99441, 0, 14994),
		col("product_category_name", "string", 32341, 0, 73), col("product_name_lenght", "bigint", 32341, 0, 66), col("senior_citizen", "bigint", 7043, 0, 2), //nolint:misspell // dataset column spelling
		col("phone_service", "string", 7043, 0, 2), col("param_1", "string", 11175629, 0, 90000), col("merchant_id", "bigint", 24386900, 0, 99890),
		col("user", "bigint", 24386900, 0, 2000), col("order_delivered_customer_date", "timestamp", 99441, 2965, 95664),
		col("date_of_birth", "date", 5000, 0, 4000),
	}
}

func TestMergeProposalTagsOnlyPersonLevelColumns(t *testing.T) {
	cols := walkSixColumns()
	labels := llm.SchemaLabels{PIIColumns: []string{"senior_citizen", "phone_service", "param_1", "product_category_name", "product_name_lenght", "merchant_id", "user", "order_delivered_customer_date", "date_of_birth"}} //nolint:misspell // dataset column spelling
	cardLike := Sample{Columns: []string{"merchant_id"}, Rows: [][]string{{"4111111111111111"}}}
	got := MergeProposal(BuildRuleProposal(cols, cardLike), labels, true).PIIColumns
	if diff := cmp.Diff([]string{"customer_id", "customer_zip_code_prefix", "user", "date_of_birth"}, got); diff != "" {
		t.Fatalf("PII (-want +got):\n%s", diff)
	}
}

func TestRevisePersonalDropsTagsAnOlderRuleGaveAndKeepsAPersonsConfirm(t *testing.T) {
	cols := walkSixColumns()
	s := Schema{Status: SchemaConfirmed, ConfirmedBy: ReadByCEAP, PIIColumns: []string{"customer_id", "customer_state", "product_category_name", "senior_citizen__h", "senior_citizen", "param_1"}}
	got, changed := RevisePersonal(s, cols)
	if !changed || !slices.Equal(got.PIIColumns, []string{"customer_id", "senior_citizen__h"}) {
		t.Fatalf("revised %v %v", changed, got.PIIColumns)
	}
	if _, again := RevisePersonal(got, cols); again {
		t.Fatal("a revised reading is revised again")
	}
	s.ConfirmedBy = "user-1"
	if _, changed := RevisePersonal(s, cols); changed {
		t.Fatal("a person's confirm was revised")
	}
}

// IBM churn, walk 7: an older rule hashed the senior citizen and phone service flags; their hashes hold 2 and 1 values.
func TestRevisePersonalDropsAHashedFlagAndSaysWhatItHolds(t *testing.T) {
	cols := []ColumnProfile{col("customer_id", "string", 7043, 0, 7043), col("senior_citizen__h", "string", 7043, 0, 2), col("phone_service__h", "string", 7043, 0, 1),
		col("card__h", "string", 7043, 0, 7000)}
	s := Schema{Status: SchemaConfirmed, ConfirmedBy: ReadByCEAP, PIIColumns: []string{"customer_id", "senior_citizen__h", "phone_service__h", "card__h"},
		Meanings: map[string]string{"senior_citizen__h": "A unique identifier for senior citizens."}}
	got, changed := RevisePersonal(s, cols)
	if !changed || !slices.Equal(got.PIIColumns, []string{"customer_id", "card__h"}) {
		t.Fatalf("revised %v %v", changed, got.PIIColumns)
	}
	if want := "senior citizen: a flag an older rule hid at load, so it holds a code for each of its values; the next load keeps the values."; got.Meanings["senior_citizen__h"] != want {
		t.Fatalf("meaning %q", got.Meanings["senior_citizen__h"])
	}
	if s.Meanings["senior_citizen__h"] != "A unique identifier for senior citizens." {
		t.Fatal("the old schema was changed in place")
	}
}

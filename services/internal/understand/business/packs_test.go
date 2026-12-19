package business

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	cpacks "github.com/quannh0308/ceap/services/internal/understand/packs"
)

func bankPacks(t *testing.T) []cpacks.Pack {
	t.Helper()
	all, err := cpacks.Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := cpacks.Resolve(all, []string{"general@1.0.0", "bank@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func paysimTable() Table {
	return Table{Dataset: "paysim", Version: 1, Rows: 5000, Key: []string{"step", "name_orig"}, Columns: []dataset.ColumnProfile{
		col("step", "bigint", 700, 5000), col("type", "string", 5, 5000), col("amount", "double", 4990, 5000),
		col("name_orig", "string", 4990, 5000), col("oldbalance_org", "double", 3000, 5000), col("name_dest", "string", 4900, 5000),
		col("is_fraud", "bigint", 2, 5000), col("cccd__h", "string", 4990, 5000),
	}}
}

func TestBankPackTagsPaySimInBankWords(t *testing.T) {
	tags := RuleRoles(paysimTable(), bankPacks(t)...)
	want := map[string][3]string{
		"step": {"time", "bank@1.0.0", "transaction_time"}, "type": {"category", "bank@1.0.0", "transaction_type"}, "amount": {"amount", "bank@1.0.0", "amount"},
		"name_orig": {"key", "", ""}, "oldbalance_org": {"amount", "bank@1.0.0", "balance"}, "name_dest": {"entity", "bank@1.0.0", "account"},
		"is_fraud": {"flag", "bank@1.0.0", "fraud_flag"}, "cccd__h": {"other", "bank@1.0.0", "citizen_id"},
	}
	for _, tag := range tags {
		if got := [3]string{tag.Role, tag.Pack, tag.PackRole}; got != want[tag.Column] {
			t.Errorf("%s: %v, want %v", tag.Column, got, want[tag.Column])
		}
	}
	if tags[6].Reason != "the column name matches the bank pack role fraud_flag" || tags[6].Source != "pack" {
		t.Errorf("reason = %+v", tags[6])
	}
}

func TestWithoutADomainPackTagsStayTheRuleTags(t *testing.T) {
	active := bankPacks(t)[:1]
	for _, tag := range RuleRoles(paysimTable(), active...) {
		if tag.Pack != "" || tag.Source != "rules" {
			t.Errorf("%s: %+v", tag.Column, tag)
		}
	}
}

func TestFlagFactsRankAboveConcentrationFacts(t *testing.T) {
	g := Group{Main: "paysim", Tables: []Table{paysimTable()}, Packs: bankPacks(t)}
	flags := FlagColumns(g)
	if len(flags) != 1 || flags[0] != "is_fraud" {
		t.Fatalf("flags = %v", flags)
	}
	facts := []Fact{
		{Kind: "concentration", Finding: "most rows are PAYMENT", Score: 4, Columns: []string{"type"}},
		{Kind: "relation", Finding: "fraud is higher for CASH_OUT", Score: 2, Columns: []string{"is_fraud", "type"}},
		{Kind: "skew", Finding: "amount is skewed", Score: 5, Columns: []string{"amount"}},
	}
	got := PickQuestions(facts, true, flags...)
	if got[0].Kind != "skew" || got[1].Kind != "relation" || got[2].Kind != "concentration" {
		t.Fatalf("order = %v %v %v", got[0].Kind, got[1].Kind, got[2].Kind)
	}
	plain := PickQuestions([]Fact{
		{Kind: "concentration", Score: 4, Columns: []string{"type"}},
		{Kind: "relation", Score: 2, Columns: []string{"is_fraud", "type"}},
	}, true)
	if plain[0].Kind != "concentration" {
		t.Fatalf("without flags the order must not change: %v", plain[0].Kind)
	}
}

func TestApplyWordsUsesPackValueWords(t *testing.T) {
	facts := []Fact{
		{Question: "Why is fraud higher for CASH_OUT?", Finding: "CASH_OUT 2.5x", Columns: []string{"type"}, Chart: []Bar{{Label: "TRANSFER"}}},
		{Finding: "CASH_OUT elsewhere", Columns: []string{"amount"}},
	}
	ApplyWords(Group{Packs: bankPacks(t)}, facts)
	if facts[0].Question != "Why is fraud higher for cash withdrawal?" || facts[0].Chart[0].Label != "transfer" || facts[1].Finding != "CASH_OUT elsewhere" {
		t.Fatalf("facts = %+v", facts)
	}
}

func TestHashedColumnsAreNeverThePersonKey(t *testing.T) {
	tb := Table{Dataset: "t", Columns: []dataset.ColumnProfile{
		col("customer_email__h", "string", 900, 1000), timeCol("paid_at"), {Name: "amount", Type: "double", DistinctCount: 500, Mean: ptr(10.0)},
	}}
	if person, _, _, ok := pickRFM(tb); ok || person != "" {
		t.Fatalf("person = %q", person)
	}
}

func TestTheModelMayGiveTheEntityKindOnlyWithADomainPack(t *testing.T) {
	tb := Table{Dataset: "n", Columns: []dataset.ColumnProfile{col("zz", "string", 999, 1000)}}
	conv := &fakeConverse{reply: `{"zz": "entity"}`}
	tagger := RoleTagger{Embed: &countingEmbedder{}, Converse: conv, Model: "m", Cache: mapCache{}}
	tags, err := tagger.TagRoles(t.Context(), Group{Main: "n", Tables: []Table{tb}, Packs: bankPacks(t)})
	if err != nil || tags[0].Role != "entity" || tags[0].Source != "llm" {
		t.Fatalf("tags = %+v err = %v", tags, err)
	}
	if !strings.Contains(conv.prompts[0], "balance (amount): account balance") || !strings.Contains(conv.prompts[0], "entity") {
		t.Fatalf("prompt = %s", conv.prompts[0])
	}
	shop, _ := tagger.TagRoles(t.Context(), Group{Main: "n", Tables: []Table{tb}})
	if shop[0].Role == "entity" || strings.Contains(conv.prompts[1], "entity") {
		t.Fatalf("shop tags = %+v prompt = %s", shop, conv.prompts[1])
	}
}

func TestFlagRateFactsReadAsPlainSharesWithPackNouns(t *testing.T) {
	zero, one := "0", "1"
	tb := Table{Dataset: "paysim", Rows: 5000, Columns: []dataset.ColumnProfile{
		{Name: "is_fraud", Type: "bigint", DistinctCount: 2, Min: &zero, Max: &one},
		{Name: "type", Type: "string", DistinctCount: 5}, {Name: "step", Type: "bigint"}, {Name: "amount", Type: "double"},
	}}
	rows := [][]string{{"CASH_OUT", "1060", "0.0283", "0.0114"}, {"PAYMENT", "900", "0.001", "0.0114"}}
	facts := rateFacts(tb, "is_fraud", "type", "SQL", rows)
	if len(facts) != 1 || facts[0].Finding != `Fraud is 2.5 times as common for type "CASH_OUT": 2.8% of 1,060 rows, against 1.1% over all 5,000 rows.` {
		t.Fatalf("facts = %+v", facts)
	}
	ApplyWords(Group{Tables: []Table{tb}, Packs: bankPacks(t)}, facts)
	if facts[0].Finding != "Fraud is 2.5 times as common for cash withdrawals: 2.8% of 1,060 rows, against 1.1% over all 5,000 rows." {
		t.Fatal(facts[0].Finding)
	}
}

func TestZeroBalancesAreNoFactAndAnEvenSpreadOfZeroIsHidden(t *testing.T) {
	bal := dataset.ColumnProfile{Name: "newbalance_orig", Type: "double", DistinctCount: 2932, NonNullCount: 5000, TopValues: []dataset.TopValue{{Value: "0.0", Count: 2080}, {Value: "10.5", Count: 3}}}
	if _, ok := mineConcentration(Table{Dataset: "paysim"}, bal); ok {
		t.Fatal("a balance that is mostly 0 is not a fact")
	}
	city := dataset.ColumnProfile{Name: "city", Type: "string", DistinctCount: 2500, NonNullCount: 100000, TopValues: []dataset.TopValue{{Value: "Hanoi", Count: 30000}}}
	f, ok := mineConcentration(Table{Dataset: "clients", Notes: &Notes{RowNoun: "client"}}, city)
	if !ok || strings.Contains(f.Finding, "even spread") || f.Finding != `30.0% of clients have city "Hanoi" (30,000 of 100,000).` {
		t.Fatalf("%v %q", ok, f.Finding)
	}
}

func TestOutlierFactsWriteNumbersInPlainDigits(t *testing.T) {
	top, mean := "1.3733576E7", 67148.0
	f, ok := mineOutlier(Table{Dataset: "paysim"}, dataset.ColumnProfile{Name: "amount", Type: "double", DistinctCount: 4999, NonNullCount: 5000, Max: &top, Mean: &mean})
	if !ok || f.Finding != "The largest amount is 13,733,576; the average is 67,148." || strings.Contains(f.Question, "paysim") || !strings.Contains(f.Question, "up to 13,733,576, 205x the average of 67,148") {
		t.Fatalf("%v %q %q", ok, f.Finding, f.Question)
	}
	if plainNumber(4.256) != "4.26" {
		t.Fatal(plainNumber(4.256))
	}
}

package business

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func twoValues(name, pos string, positives, rows int64) dataset.ColumnProfile {
	c := col(name, "int", 2, rows)
	neg := "0"
	if pos == "true" {
		neg = "false"
	}
	c.TopValues = []dataset.TopValue{{Value: neg, Count: rows - positives}, {Value: pos, Count: positives}}
	return c
}

func TestFindLabelsPicksOneLabelPerTableAndMarksTheRuleFlag(t *testing.T) {
	pays := Table{Dataset: "pays", Rows: 1000, Columns: []dataset.ColumnProfile{
		col("amount", "double", 900, 1000), twoValues("is_flagged_fraud", "1", 2, 1000), twoValues("is_fraud", "1", 13, 1000),
		twoValues("returned", "1", 800, 1000), twoValues("is_probe", "true", 5, 1000)}}
	got := FindLabels(Group{Tables: []Table{pays}, Packs: bankPacks(t)})
	if len(got) != 1 {
		t.Fatalf("labels = %+v", got)
	}
	l := got[0]
	if l.Column != "is_fraud" || l.Positives != 13 || l.Rule != "is_flagged_fraud" || strings.Join(l.Others, ",") != "returned" || l.Learnable() {
		t.Errorf("label = %+v", l)
	}
	if len(l.Leakage) != 1 || l.Leakage[0].Column != "is_probe" {
		t.Errorf("leakage = %+v", l.Leakage)
	}
}

func TestFindLabelsPrefersARateBetweenTheBoundsWithoutAPack(t *testing.T) {
	t1 := Table{Dataset: "subs", Rows: 10000, Columns: []dataset.ColumnProfile{twoValues("cancelled", "1", 9000, 10000), twoValues("churned", "true", 1200, 10000)}}
	got := FindLabels(Group{Tables: []Table{t1}})
	if len(got) != 1 || got[0].Column != "churned" || got[0].Positive != "true" || !got[0].Learnable() {
		t.Fatalf("labels = %+v", got)
	}
	plain := Table{Dataset: "x", Rows: 10, Columns: []dataset.ColumnProfile{twoValues("is_member", "1", 3, 10)}}
	if got := FindLabels(Group{Tables: []Table{plain}}); len(got) != 0 {
		t.Errorf("a two-value column with no outcome name is a label: %+v", got)
	}
}

func TestFindLabelsRefusesTheEpisodeTableJoinedOnAGeneratorColumn(t *testing.T) {
	hist := Table{Dataset: "card_history", Rows: 100, Columns: []dataset.ColumnProfile{col("card", "bigint", 10, 100), col("episode", "int", 5, 100),
		twoValues("is_fraud", "1", 60, 100), twoValues("fraud_copy", "1", 60, 100)}}
	eps := Table{Dataset: "card_episodes", Rows: 5, Columns: []dataset.ColumnProfile{col("episode", "int", 5, 5), col("card", "bigint", 5, 5), col("kind", "string", 3, 5)}}
	l := FindLabels(Group{Tables: []Table{hist, eps}})[0]
	got := map[string]string{}
	for _, k := range l.Leakage {
		got[k.Dataset+"."+k.Column] = k.Reason
	}
	if got["card_history.episode"] == "" || got["card_episodes.kind"] == "" || got["card_episodes.episode"] == "" || got["card_episodes.card"] != "" {
		t.Errorf("leakage = %v", got)
	}
	if !strings.HasPrefix(got["card_history.fraud_copy"], "a copy of is_fraud") {
		t.Errorf("copy = %v", got)
	}
}

func TestSegmentWordsFollowThePacks(t *testing.T) {
	if SegmentWord(bankPacks(t), "champions") != "most active" || SegmentWord(bankPacks(t), "dormant") != "inactive" || SegmentWord(nil, "champions") != "champions" {
		t.Error("segment words")
	}
	p := RFMProbes(Group{Packs: bankPacks(t), Tables: []Table{{Dataset: "pay", Version: 1, Columns: []dataset.ColumnProfile{
		col("client_id", "string", 900, 1000), timeCol("at"), amountCol("amount")}}}})[0]
	f := p.Facts([][]string{{"dormant", "60", "40"}, {"champions", "30", "40"}, {"loyal", "20", "40"}})[0]
	text := f.Question + f.Finding
	if strings.Contains(text, "champions") || strings.Contains(text, "loyal") || !strings.Contains(f.Finding, "30 most active") ||
		!strings.HasSuffix(f.Question, "most active, regular, new, slowing or inactive?") {
		t.Errorf("fact = %q %q", f.Question, f.Finding)
	}
}

func TestAsksForReviewsNeedsTheShopPackAndADeliveryTime(t *testing.T) {
	g := shopGroup()
	if !AsksForReviews(g) {
		t.Fatal("the shop group asks for reviews")
	}
	g.Packs = bankPacks(t)
	if AsksForReviews(g) {
		t.Error("a bank family must not ask for reviews")
	}
}

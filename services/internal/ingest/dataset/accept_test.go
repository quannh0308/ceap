package dataset

import (
	"slices"
	"testing"
	"time"
)

func TestAcceptReadingConfirmsAConfidentModelReading(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 500, time.UTC)
	s := Schema{Status: SchemaProposed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"stock_code": "product code"}}
	got, ok := AcceptReading(s, retailProfile(), at)
	if !ok || got.Status != SchemaConfirmed || got.ConfirmedBy != ReadByCEAP || !got.ConfirmedAt.Equal(at.Truncate(time.Second)) || !got.AcceptedByCEAP() {
		t.Fatalf("accepted %v %+v", ok, got)
	}
	if s.Status != SchemaProposed {
		t.Fatal("the proposal is not changed in place")
	}
}

func TestAcceptReadingKeysATableWithNoUniqueColumnByTheSuggestedPair(t *testing.T) {
	s := Schema{Status: SchemaNeedsInput, Source: SourceLLM, TimeColumn: "invoice_date", SuggestedKey: []string{"invoice", "stock_code"},
		Reasons: []string{"x", noKeyReason}}
	got, ok := AcceptReading(s, retailProfile(), time.Unix(0, 0))
	if !ok || !slices.Equal(got.EntityKey, []string{"invoice", "stock_code"}) || slices.Contains(got.Reasons, noKeyReason) || len(got.Reasons) != 2 {
		t.Fatalf("accepted %v %+v", ok, got)
	}
}

func TestAcceptReadingLeavesAnUnsureReadingToAPerson(t *testing.T) {
	cases := map[string]Schema{
		"rules only":     {Status: SchemaProposed, Source: SourceRules, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date"},
		"no key at all":  {Status: SchemaNeedsInput, Source: SourceLLM, TimeColumn: "invoice_date"},
		"no time column": {Status: SchemaProposed, Source: SourceLLM, EntityKey: []string{"stock_code"}},
		"unknown key":    {Status: SchemaProposed, Source: SourcePrevious, EntityKey: []string{"ghost"}, TimeColumn: "invoice_date"},
		"confirmed":      {Status: SchemaConfirmed, Source: SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", ConfirmedBy: "sub-1"},
	}
	for name, s := range cases {
		if got, ok := AcceptReading(s, retailProfile(), time.Unix(0, 0)); ok || got.ConfirmedBy == ReadByCEAP {
			t.Errorf("%s: accepted %+v", name, got)
		}
	}
}

func TestCorrectsComparesTheKeyTimeAndPersonalColumns(t *testing.T) {
	a := Schema{EntityKey: []string{"a", "b"}, TimeColumn: "t", PIIColumns: []string{"p"}, Meanings: map[string]string{"a": "x"}}
	b := a
	b.EntityKey, b.Meanings = []string{"b", "a"}, map[string]string{"a": "y"}
	if Corrects(a, b) {
		t.Fatal("the same key in another order and a new meaning are no correction")
	}
	b.TimeColumn = "u"
	if !Corrects(a, b) {
		t.Fatal("a new time column is a correction")
	}
}

package dataset

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func storyProfile() []ColumnProfile {
	from, to := "2009-12-01 07:45:00", "2011-12-09 12:50:00"
	return []ColumnProfile{
		{Name: "invoice_date", Type: "timestamp", Min: &from, Max: &to},
		{Name: "country", Type: "string", DistinctCount: 42},
	}
}

func TestDescribeDatasetBuildsAFallbackFromTheProfile(t *testing.T) {
	d := Dataset{RowCount: 1067371, ColumnCount: 8, Schema: Schema{EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", PIIColumns: []string{"customer_id"}}}
	want := []string{
		"1,067,371 rows from Dec 2009 to Dec 2011 in 42 countries, each about one stock code.",
		"It has 8 columns, dated by invoice date, and customer id is personal data that CEAP never shows.",
	}
	if diff := cmp.Diff(want, DescribeDataset(d, storyProfile())); diff != "" {
		t.Fatal(diff)
	}
	d.Schema.RowNoun = "product line"
	if got := DescribeDataset(d, nil)[0]; got != "1,067,371 product lines, each about one stock code." {
		t.Fatalf("got %q", got)
	}
	d.Schema.About = []string{"Written by the proposer."}
	if got := DescribeDataset(d, nil); len(got) != 1 || got[0] != "Written by the proposer." {
		t.Fatalf("got %v", got)
	}
}

func TestDescribeSpan(t *testing.T) {
	same, bad := "2010-01-02", "soon"
	if got := describeSpan(&ColumnProfile{Min: &same, Max: &same}); got != "in Jan 2010" {
		t.Fatalf("got %q", got)
	}
	if describeSpan(&ColumnProfile{Min: &bad, Max: &same}) != "" || describeSpan(nil) != "" || describeSpan(&ColumnProfile{Min: &same}) != "" {
		t.Fatal("expected no span")
	}
	short := "2010-01-0x"
	if describeSpan(&ColumnProfile{Min: &short, Max: &same}) != "" {
		t.Fatal("expected no span for a bad date")
	}
}

func TestDescribeUses(t *testing.T) {
	d := Dataset{Schema: Schema{TimeColumn: "day", PIIColumns: []string{"email"}}}
	want := []string{"Filling in missing descriptions", "Asking the people in it about their records, where a person is known", "Seeing how the numbers change from day to day"}
	if diff := cmp.Diff(want, DescribeUses(d, []string{"description"})); diff != "" {
		t.Fatal(diff)
	}
	d.Schema.GoodFor = []string{"Filling product descriptions"}
	if got := DescribeUses(d, nil); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

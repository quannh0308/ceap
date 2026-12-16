package story

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

func storyProfile() []dataset.ColumnProfile {
	from, to := "2009-12-01 07:45:00", "2011-12-09 12:50:00"
	return []dataset.ColumnProfile{
		{Name: "invoice_date", Type: "timestamp", Min: &from, Max: &to},
		{Name: "country", Type: "string", DistinctCount: 42},
	}
}

func TestDescribeDatasetBuildsAFallbackFromTheProfile(t *testing.T) {
	d := dataset.Dataset{RowCount: 1067371, ColumnCount: 8, Schema: dataset.Schema{EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", PIIColumns: []string{"customer_id"}}}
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
	d.Schema.About = []string{"It covers multiple countries, from an unspecified start date to an unspecified end date.", "Written by the proposer."}
	if got := DescribeDataset(d, nil); len(got) != 1 || got[0] != "Written by the proposer." {
		t.Fatalf("a guessed sentence is dropped: %v", got)
	}
	d.Schema.About = d.Schema.About[:1]
	if got := DescribeDataset(d, nil)[0]; got != "1,067,371 product lines, each about one stock code." {
		t.Fatalf("only guesses: CEAP writes its own text, got %q", got)
	}
}

func TestDescribeSpan(t *testing.T) {
	same, bad := "2010-01-02", "soon"
	if got := describeSpan(&dataset.ColumnProfile{Min: &same, Max: &same}); got != "in Jan 2010" {
		t.Fatalf("got %q", got)
	}
	if describeSpan(&dataset.ColumnProfile{Min: &bad, Max: &same}) != "" || describeSpan(nil) != "" || describeSpan(&dataset.ColumnProfile{Min: &same}) != "" {
		t.Fatal("expected no span")
	}
	short := "2010-01-0x"
	if describeSpan(&dataset.ColumnProfile{Min: &short, Max: &same}) != "" {
		t.Fatal("expected no span for a bad date")
	}
}

func TestDescribeUses(t *testing.T) {
	uses := []check.Use{{Template: "catalog-fill", Text: "Fill the 3 missing descriptions (catalog-fill)."}}
	d := dataset.Dataset{Schema: dataset.Schema{TimeColumn: "day", GoodFor: []string{"fraud-check: hold payments"}}}
	if diff := cmp.Diff([]string{uses[0].Text}, DescribeUses(d, uses)); diff != "" {
		t.Fatal(diff)
	}
	d.Schema.GoodFor = []string{"Fill the 3 blank descriptions from sibling rows (catalog-fill)."}
	if got := DescribeUses(d, uses); got[0] != d.Schema.GoodFor[0] {
		t.Fatalf("got %v", got)
	}
	if got := DescribeUses(d, nil); len(got) != 1 || !strings.Contains(got[0], "day to day") {
		t.Fatalf("got %v", got)
	}
	if got := DescribeUses(dataset.Dataset{}, nil); len(got) != 1 || strings.Contains(got[0], "day to day") {
		t.Fatalf("got %v", got)
	}
}

func TestListColumnNamesFallsBackToTheMeanings(t *testing.T) {
	s := dataset.Schema{Meanings: map[string]string{"b": "", "a": ""}}
	if diff := cmp.Diff([]string{"a", "b"}, ListColumnNames(nil, s)); diff != "" {
		t.Fatal(diff)
	}
	if diff := cmp.Diff([]string{"x"}, ListColumnNames([]dataset.ColumnProfile{{Name: "x"}}, s)); diff != "" {
		t.Fatal(diff)
	}
}

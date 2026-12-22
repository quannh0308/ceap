package home

import "testing"

func TestDataInOneMonthNamesTheMonthOnce(t *testing.T) {
	if got := spanWords("Jan 2024", "Jan 2024"); got != "Jan 2024" {
		t.Fatal(got)
	}
	if got := spanWords("Jan 2012", "Jul 2012"); got != "Jan 2012 to Jul 2012" {
		t.Fatal(got)
	}
	n := Numbers{From: "2024-01-01", To: "2024-01-31", Tables: []TableNumbers{{Noun: "taxi trip", Rows: 10}}, Rows: 10}
	if got := describeKind("", n, ", Jan 2024"); got != "Taxi trips in Jan 2024." {
		t.Fatal(got)
	}
}

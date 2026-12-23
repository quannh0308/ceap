package home

import "testing"

func TestAnIssueNamesItsColumnWhateverCheckWroteIt(t *testing.T) {
	for _, c := range [][3]string{
		{"ratecode id", "Empty when passenger count is not set, as expected.", "Ratecode id: empty when passenger count is not set, as expected."},
		{"amount", "Unusual records", "Amount: unusual records"},
		{"visit date", "No visit date", "No visit date"},
		{"", "Late rows", "Late rows"},
	} {
		if got := namedLabel(c[0], c[1]); got != c[2] {
			t.Errorf("namedLabel(%q, %q) = %q", c[0], c[1], got)
		}
	}
}

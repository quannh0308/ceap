package analyst

import "testing"

func TestAMeasureCodeReadsAsItsDefinitionInWords(t *testing.T) {
	for _, c := range []struct{ name, measure, want string }{
		{"M1", "rows", "rows"},
		{"share:outcome/rows", "share:outcome/rows", "share of rows with the outcome"},
		{"", "mean:fare_amount", "mean fare amount"},
		{"X2", "sum:price", "total price"},
		{"Ride_count", "rows", "Ride_count"},
		{"orders", "share:card/rows", "orders"},
	} {
		if got := readableName(c.name, c.measure); got != c.want {
			t.Errorf("readableName(%q, %q) = %q, want %q", c.name, c.measure, got, c.want)
		}
	}
}

package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestEmptyByDesignNamesEveryBlankThatIsNoGap(t *testing.T) {
	rows := int64(962_681_221)
	cols := []dataset.ColumnProfile{
		{Name: "airport_fee", RowCount: rows, NullCount: rows - 1},
		{Name: "store_and_fwd_flag", RowCount: rows, NullCount: 304_030_531},
		{Name: "improvement_surcharge", RowCount: rows, NullCount: 53_750_503},
		{Name: "tip_amount", RowCount: rows, NullCount: 5_000_000},
	}
	f := Family{Members: []Member{{Table: business.Table{Dataset: "nyc", Rows: rows, Columns: cols}}},
		Explained: []Explained{
			{Dataset: "nyc", Column: "store_and_fwd_flag", Rows: 303_961_915, Why: "Not recorded by vendor 2", PerValue: true},
			{Dataset: "nyc", Column: "improvement_surcharge", Rows: 53_750_360, Why: "Missing for Aug 2014 to Nov 2014"},
		}}
	got := EmptyByDesign(f, "nyc")
	for _, c := range []string{"airport_fee", "store_and_fwd_flag", "improvement_surcharge"} {
		if got[c] == "" {
			t.Errorf("%s is no gap and needs a reason: %v", c, got)
		}
	}
	if _, ok := got["tip_amount"]; ok {
		t.Errorf("tip amount blanks nothing explains are a gap: %v", got)
	}
}

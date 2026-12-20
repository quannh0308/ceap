package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestASmallerTableWithTheSameColumnsAndDatesInsideReadsAsATestCopy(t *testing.T) {
	day := func(v string) *string { return &v }
	cols := func(from, to string) []dataset.ColumnProfile {
		return []dataset.ColumnProfile{{Name: "pickup", Min: day(from), Max: day(to)}, {Name: "fare"}, {Name: "tip"}}
	}
	slice := business.Table{Dataset: "tlc_slice", Rows: 10, Time: "pickup", Columns: cols("2012-01-01 00:00", "2012-07-31 23:00")}
	full := business.Table{Dataset: "nyc_yellow", Rows: 100, Columns: cols("2011-01-01", "2016-12-31")}
	c, ok := FindCopyOf(slice, full)
	if !ok || c.Text != "A test copy of nyc_yellow: 3 of its columns, Jan 2012 to Jul 2012 inside its Jan 2011 to Dec 2016, 10 of its 100 rows." {
		t.Fatalf("copy = %+v %v", c, ok)
	}
	if _, ok := FindCopyOf(full, slice); ok {
		t.Fatal("the larger table is not a copy of the smaller one")
	}
}

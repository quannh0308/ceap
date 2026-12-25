package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestAnExactCopyWithNoTimeColumnReadsAsACopy(t *testing.T) {
	lo, hi := "1", "72"
	cols := []dataset.ColumnProfile{{Name: "customer_id", DistinctCount: 7043}, {Name: "tenure", DistinctCount: 73, Min: &lo, Max: &hi}}
	orig := business.Table{Dataset: "ibm_telco_churn", Rows: 7043, Columns: cols}
	copied := business.Table{Dataset: "check_ibm_telco_churn", Rows: 7043, Columns: cols}
	c, ok := FindExactCopy(copied, orig)
	if !ok || c.Dataset != "ibm_telco_churn" {
		t.Fatalf("exact copy: %+v %v", c, ok)
	}
	other := []dataset.ColumnProfile{{Name: "customer_id", DistinctCount: 7043}, {Name: "tenure", DistinctCount: 70, Min: &lo, Max: &hi}}
	if _, ok := FindExactCopy(copied, business.Table{Dataset: "x", Rows: 7043, Columns: other}); ok {
		t.Fatal("a table with other values is no copy")
	}
	if _, ok := FindExactCopy(copied, business.Table{Dataset: "y", Rows: 7000, Columns: cols}); ok {
		t.Fatal("a table with other rows is no exact copy")
	}
}

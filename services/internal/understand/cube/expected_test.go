package cube

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type fakeRows struct {
	rows []readout.Row
	sql  string
}

func (f *fakeRows) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	f.sql = sql
	return f.rows, nil
}

func TestBlanksThatFollowAnotherColumnReadAsExpected(t *testing.T) {
	tbl := business.Table{Dataset: "fin_trans", Version: 1, Rows: 1000, Columns: []dataset.ColumnProfile{
		{Name: "operation", DistinctCount: 3}, {Name: "bank", NullCount: 700, DistinctCount: 13}, {Name: "note", NullCount: 50, DistinctCount: 900}}}
	q := &fakeRows{rows: []readout.Row{
		{"VYBER", "", "500", "500", "40", "1"}, {"VKLAD", "", "200", "200", "5", "1"}, {"PREVOD", "", "300", "0", "5", "1"},
		{"", "x", "1000", "700", "50", "2"}}}
	got, err := FindExpectedEmpty(context.Background(), q, tbl)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Column != "bank" || got[0].Rows != 700 || got[0].Text != "Set only when operation is PREVOD, and empty otherwise, as expected." {
		t.Fatalf("starts = %+v", got)
	}
	if !strings.Contains(q.sql, "GROUPING SETS") {
		t.Fatalf("sql = %s", q.sql)
	}
}

func TestANumberedSeriesWhoseBlanksGrowReadsAsExpected(t *testing.T) {
	tbl := business.Table{Dataset: "hdfs", Rows: 100, Columns: []dataset.ColumnProfile{
		{Name: "param_1", NullCount: 1}, {Name: "param_2", NullCount: 10}, {Name: "param_3", NullCount: 60}, {Name: "param_4", NullCount: 100}}}
	got, err := FindExpectedEmpty(context.Background(), nil, tbl)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Text != "Empty when a row has fewer than 3 param values, as expected." || got[0].Text != "Empty when a row has no param values, as expected." {
		t.Fatalf("starts = %+v", got)
	}
}

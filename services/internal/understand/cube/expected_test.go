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

func TestBlanksMostlyOnCashOperationsReadAsExpected(t *testing.T) {
	tbl := business.Table{Dataset: "fin_trans", Version: 2, Rows: 1_056_320, Columns: []dataset.ColumnProfile{
		{Name: "operation", DistinctCount: 6}, {Name: "account", NullCount: 760_931, DistinctCount: 7000}}}
	q := &fakeRows{rows: []readout.Row{
		{"", "183114", "183114", "0"}, {"VKLAD", "156743", "156743", "0"}, {"VYBER", "434918", "421073", "0"},
		{"PREVOD NA UCET", "208283", "1", "0"}, {"PREVOD Z UCTU", "65226", "0", "0"}, {"VYBER KARTOU", "8036", "0", "0"}}}
	got, err := FindExpectedEmpty(context.Background(), q, tbl)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Rows != 760_930 || got[0].Text != "Empty only where operation is VKLAD, VYBER or not set, as expected." {
		t.Fatalf("starts = %+v", got)
	}
}

func TestAMixedValueWithNoWhollyBlankOneIsAGap(t *testing.T) {
	values := []valueCount{{value: "a", rows: 100, empty: 96}, {value: "b", rows: 100, empty: 0}}
	if _, ok := followStart("t", "c", "kind", values); ok {
		t.Fatal("blanks mostly on one value but wholly on none are a gap")
	}
}

func TestANegativeBandReadsFromItsLargerSize(t *testing.T) {
	if got := BandWords("-100.00 to 1000.00"); got != "minus 1,000 to minus 100" {
		t.Fatalf("got %q", got)
	}
	if got := BandWords("100.00 to 1000.00"); got != "100 to 1,000" {
		t.Fatalf("got %q", got)
	}
}

func TestOrdersNeverShippedReadTheirCarrierAndApprovalBlanksAsExpected(t *testing.T) {
	values := func(col int) []valueCount {
		rows := [][4]float64{{96478, 2, 14}, {1107, 0, 0}, {625, 550, 141}, {609, 609, 0}, {314, 314, 0}, {301, 301, 0}, {5, 5, 5}, {2, 2, 0}}
		names := []string{"delivered", "shipped", "canceled", "unavailable", "invoiced", "processing", "created", "approved"}
		out := make([]valueCount, len(rows))
		for i, r := range rows {
			out[i] = valueCount{value: names[i], rows: r[0], empty: r[col]}
		}
		return out
	}
	carrier, ok := followStart("olist_orders", "order_delivered_carrier_date", "order_status", values(1))
	if !ok || carrier.Rows != 1781 || carrier.Text != "Empty only where order status is approved, canceled, created, invoiced, processing or unavailable, as expected." {
		t.Fatalf("carrier = %+v %v", carrier, ok)
	}
	approved, ok := followStart("olist_orders", "order_approved_at", "order_status", values(2))
	if !ok || approved.Rows != 146 || approved.Text != "Empty only where order status is canceled or created, as expected." {
		t.Fatalf("approved = %+v %v", approved, ok)
	}
}

func TestOnlinePaymentsLeaveTheMerchantStateBlankByDesign(t *testing.T) {
	tbl := business.Table{Dataset: "card_history", Version: 8, Rows: 24_937_300, Columns: []dataset.ColumnProfile{
		{Name: "use_chip", DistinctCount: 3},
		{Name: "merchant_state", DistinctCount: 223, TopValues: []dataset.TopValue{{Value: "", Count: 2_905_125}, {Value: "CA", Count: 2_603_332}}}}}
	q := &fakeRows{rows: []readout.Row{
		{"Swipe Transaction", "15629136", "0", "0"}, {"Chip Transaction", "6410514", "7475", "0"}, {"Online Transaction", "2897650", "2897650", "0"}}}
	got, err := FindExpectedEmpty(context.Background(), q, tbl)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Rows != 2_897_650 || got[0].Text != "Empty when use chip is Online Transaction, as expected." {
		t.Fatalf("starts = %+v", got)
	}
	if !strings.Contains(q.sql, `trim(CAST("merchant_state" AS varchar)) = ''`) {
		t.Fatalf("sql = %s", q.sql)
	}
}

func TestBlanksSpreadOverACommonValueAreAGap(t *testing.T) {
	values := []valueCount{{value: "a", rows: 100, empty: 100}, {value: "b", rows: 1000, empty: 300}, {value: "c", rows: 1000, empty: 0}}
	if _, ok := followStart("t", "c", "kind", values); ok {
		t.Fatal("a common value blank on some rows is a gap")
	}
}

type queuedRows struct {
	answers [][]readout.Row
	sqls    []string
}

func (f *queuedRows) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	f.sqls = append(f.sqls, sql)
	out := f.answers[0]
	f.answers = f.answers[1:]
	return out, nil
}

// Weather stations, walk 7: 82,222 of 198,836 station and element series never write an observation time.
func TestAColumnSomeStationsNeverRecordReadsAsExpected(t *testing.T) {
	tbl := business.Table{Dataset: "noaa", Version: 2, Rows: 38_294_489, Key: []string{"id"}, Columns: []dataset.ColumnProfile{
		{Name: "id", DistinctCount: 44_430}, {Name: "element", Type: "string", DistinctCount: 73}, {Name: "q_flag", Type: "string", DistinctCount: 14},
		{Name: "obs_time", NullCount: 19_550_405, DistinctCount: 1441}}}
	q := &queuedRows{answers: [][]readout.Row{nil, {{"198836", "82222", "116113", "19505899", "19550405"}}}}
	got, err := FindExpectedEmpty(context.Background(), q, tbl)
	if err != nil {
		t.Fatal(err)
	}
	want := "Never recorded on 82,222 of 198,836 id and element series, and only on some rows of others: the source leaves it out, as expected."
	if len(got) != 1 || got[0].Column != "obs_time" || got[0].Rows != 19_550_405 || got[0].Text != want || len(q.sqls) != 2 || !strings.Contains(q.sqls[1], `"element" AS k1`) {
		t.Fatalf("starts = %+v sqls %v", got, q.sqls)
	}
	q = &queuedRows{answers: [][]readout.Row{nil, {{"198836", "100", "116113", "1000000", "19550405"}}}}
	if got, _ := FindExpectedEmpty(context.Background(), q, tbl); len(got) != 0 {
		t.Fatalf("blanks spread over stations that record it are a gap: %+v", got)
	}
}

// Central Park weather, walk 7: one station keyed by day, so a day and an element hold one row; the series are the
// elements, and 54 of 59 never write an observation time.
func TestAColumnSomeElementsNeverRecordReadsAsExpected(t *testing.T) {
	tbl := business.Table{Dataset: "weather_central_park", Version: 1, Rows: 466_034, Key: []string{"date"}, Columns: []dataset.ColumnProfile{
		{Name: "date", DistinctCount: 57_510}, {Name: "element", Type: "string", DistinctCount: 59}, {Name: "obs_time", NullCount: 373_795, DistinctCount: 2}}}
	q := &queuedRows{answers: [][]readout.Row{nil, {{"59", "54", "0", "251855", "373795"}}}}
	got, err := FindExpectedEmpty(context.Background(), q, tbl)
	want := "Never recorded on 54 of 59 element series, and only on some rows of others: the source leaves it out, as expected."
	if err != nil || len(got) != 1 || got[0].Text != want || len(q.sqls) != 2 || strings.Contains(q.sqls[1], `"date"`) {
		t.Fatalf("starts = %+v %v sqls %v", got, err, q.sqls)
	}
}

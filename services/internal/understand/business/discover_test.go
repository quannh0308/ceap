package business

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type shareRunner map[string]string

func (s shareRunner) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	for table, hit := range s {
		if strings.Contains(sql, `"ds_`+table+`"`) {
			return []readout.Row{{"100", hit}}, nil
		}
	}
	return []readout.Row{{"100", "0"}}, nil
}

type countingGate struct {
	reserved []float64
	settled  int
	refuse   error
}

func (c *countingGate) ReserveProbes(_ context.Context, usd float64) (string, error) {
	c.reserved = append(c.reserved, usd)
	return fmt.Sprint(len(c.reserved)), c.refuse
}

func (c *countingGate) SettleProbes(context.Context, string, float64) error {
	c.settled++
	return nil
}

func wideFamily(n int) (Sources, Group, []dataset.Dataset, shareRunner) {
	main := Table{Dataset: "acct", Version: 1, Rows: 20_000_000, Key: []string{"account_id"},
		Columns: []dataset.ColumnProfile{{Name: "account_id"}}}
	versions, profiles, hits := fakeVersions{}, fakeProfiles{}, shareRunner{}
	var all []dataset.Dataset
	for i := range n {
		id := fmt.Sprintf("t%02d", i)
		d := ready(id, 1, "row_id")
		d.RowCount = 1000
		d.Schema.Meanings["account_id"] = "account"
		versions[id], profiles[id] = []dataset.Dataset{d}, []dataset.ColumnProfile{{Name: "row_id"}, {Name: "account_id"}}
		all = append(all, d)
		hits[id] = fmt.Sprint(51 + i)
	}
	return Sources{Versions: versions, Profiles: profiles}, Group{Main: "acct", Tables: []Table{main}}, all, hits
}

func TestDiscoverKeepsTheStrongestLinksUpToTheCapAndNamesTheRest(t *testing.T) {
	s, g, all, q := wideFamily(23)
	gate := &countingGate{}
	s.Probes = gate
	got, err := Discover(context.Background(), q, s, g, all)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Tables) != MaxTables || len(got.LeftOut) != 4 {
		t.Fatalf("tables %d, left out %v", len(got.Tables), got.LeftOut)
	}
	for _, weak := range []string{"t00", "t01", "t02", "t03"} {
		if got.Table(weak).Dataset != "" {
			t.Errorf("%s has the weakest overlap and should be left out", weak)
		}
	}
	if len(gate.reserved) != 1 || gate.settled != 1 || gate.reserved[0] <= 0 {
		t.Fatalf("one reservation per probe round, got %v settled %d", gate.reserved, gate.settled)
	}
}

func TestDiscoverStopsWhenTheGateRefusesTheProbes(t *testing.T) {
	s, g, all, q := wideFamily(3)
	s.Probes = &countingGate{refuse: fmt.Errorf("over the limit")}
	if _, err := Discover(context.Background(), q, s, g, all); err == nil {
		t.Fatal("a refused probe round must not run its queries")
	}
}

func TestOverlapProbesHashFilterBothSidesAboveTenMillionRows(t *testing.T) {
	_, g, _, _ := wideFamily(1)
	c := Candidate{Table: Table{Dataset: "t00", Rows: 1000}, Column: "account_id", Child: "t00"}
	sql := OverlapSQL(g, c)
	if strings.Count(sql, "xxhash64") != 2 || !strings.Contains(sql, "SELECT DISTINCT CAST(\"account_id\" AS varchar) k") {
		t.Fatalf("both sides keep one key column and the same hash bucket: %s", sql)
	}
	g.Tables[0].Rows = 5000
	if strings.Contains(OverlapSQL(g, c), "xxhash64") {
		t.Fatal("small tables read every key")
	}
	if usd := ProbeUSD(g, c); usd != AthenaMinBytes/1e12*AthenaUSDPerTB {
		t.Fatalf("a small probe costs the Athena minimum, got %v", usd)
	}
}

func TestACountByMonthFindsWhenAColumnStartedToBeCollected(t *testing.T) {
	tb := Table{Dataset: "taxi", Version: 2, Rows: 1000, Time: "pickup", Columns: []dataset.ColumnProfile{
		{Name: "pickup"}, {Name: "surcharge", NullCount: 400}, {Name: "flag", NullCount: 300}, {Name: "fare"},
	}}
	sql, cols := CollectedSQL(tb, sampleOf(tb))
	if len(cols) != 2 || !strings.Contains(sql, `"ds_taxi__sample" WHERE _dataset_version = 2`) || !strings.Contains(sql, `count("surcharge"), count("flag")`) {
		t.Fatalf("sql %s cols %v", sql, cols)
	}
	rows := []readout.Row{
		{"2014-11-01 00:00:00.000", "20", "0", "15"}, {"2014-12-01 00:00:00.000", "20", "0", "0"},
		{"2015-01-01 00:00:00.000", "30", "30", "20"}, {"2015-02-01 00:00:00.000", "30", "29", "30"},
	}
	got := readCollected(tb, cols, rows)
	if len(got) != 1 || got[0].Column != "surcharge" || got[0].Since != "2015-01-01" || got[0].RowsBefore != 400 {
		t.Fatalf("collected %+v", got)
	}
	sparse := []readout.Row{{"1997-03-01 00:00:00.000", "10", "0", "1"}, {"1997-04-01 00:00:00.000", "90", "6", "1"}}
	if got := readCollected(tb, cols, sparse); len(got) != 0 {
		t.Fatalf("a column filled in 6 of 90 rows after its first value is sparse, not collected since: %+v", got)
	}
	gate := &countingGate{}
	q := fixedRunner(rows)
	found, err := FindCollected(context.Background(), q, gate, Group{Tables: []Table{tb}})
	if err != nil || len(found) != 1 || len(gate.reserved) != 1 || gate.settled != 1 {
		t.Fatalf("found %+v err %v gate %+v", found, err, gate)
	}
}

type fixedRunner []readout.Row

func (f fixedRunner) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	return f, nil
}

func TestAForeignKeyNameLinksTablesWhoseColumnsDiffer(t *testing.T) {
	account := Table{Dataset: "fin_account", Version: 2, Rows: 4500, Key: []string{"fk_district_district_id"},
		Columns: []dataset.ColumnProfile{{Name: "pk"}, {Name: "district_id"}, {Name: "fk_district_district_id"}}}
	g := Group{Main: "fin_account", Tables: []Table{account}}
	loan := ready("fin_loan", 2, "fk_account_account_id")
	loan.Schema.Meanings = map[string]string{"pk": "row", "account_id": "account", "fk_account_account_id": "account row"}
	district := ready("fin_district", 2, "pk")
	district.Schema.Meanings = map[string]string{"pk": "row", "a2": "name"}
	got := FindCandidates(g, []dataset.Dataset{loan, district})
	if len(got) != 2 {
		t.Fatalf("candidates %+v", got)
	}
	if c := got[0]; c.Child != "fin_loan" || c.Parent != "fin_account" || c.Column != "fk_account_account_id" || c.ParentColumn != "pk" {
		t.Fatalf("loan %+v", c)
	}
	if c := got[1]; c.Child != "fin_account" || c.Parent != "fin_district" || c.Column != "fk_district_district_id" || c.ParentColumn != "pk" {
		t.Fatalf("district %+v", c)
	}
	sql := OverlapSQL(g, got[0])
	if !strings.Contains(sql, `CAST("fk_account_account_id" AS varchar) k FROM (SELECT * FROM "ds_fin_loan"`) || !strings.Contains(sql, `CAST("pk" AS varchar) k FROM (SELECT * FROM "ds_fin_account"`) {
		t.Fatalf("sql %s", sql)
	}
}

// A fresh account's confirmed keys may name two columns, such as customer_id and customer_unique_id. The table still
// links through the column that names its own rows, so a family takes it whichever came first.
func TestATwoColumnKeyLinksThroughTheColumnThatNamesItsOwnRows(t *testing.T) {
	for id, want := range map[string][]string{
		"olist_orders":        {"order_id"},
		"olist_customers":     {"customer_id"},
		"olist_order_reviews": {"review_id"},
		"telco_cells":         {"cell_id"},
		"telco_plans":         {"plan"},
		"nyc_yellow":          {"tpep_pickup_datetime", "tpep_dropoff_datetime"},
	} {
		key := map[string][]string{"olist_orders": {"order_id", "customer_id"}, "olist_customers": {"customer_id", "customer_unique_id"},
			"olist_order_reviews": {"review_id", "order_id"}, "telco_cells": {"cell_id", "site"}, "telco_plans": {"plan"},
			"nyc_yellow": {"tpep_pickup_datetime", "tpep_dropoff_datetime"}}[id]
		if got := OwnKey(id, key); !slices.Equal(got, want) {
			t.Fatalf("%s key %v, want %v", id, got, want)
		}
	}
	orders := Table{Dataset: "olist_orders", Version: 2, Rows: 99441, Key: []string{"order_id"},
		Columns: []dataset.ColumnProfile{{Name: "order_id"}, {Name: "customer_id"}, {Name: "order_purchase_timestamp"}}}
	customers := ready("olist_customers", 2, "customer_id", "customer_unique_id")
	customers.Schema.Meanings = map[string]string{"customer_id": "customer", "customer_unique_id": "person", "customer_state": "state"}
	got := FindCandidates(Group{Main: "olist_orders", Tables: []Table{orders}}, []dataset.Dataset{customers})
	if len(got) != 1 || got[0].Column != "customer_id" || got[0].Child != "olist_orders" {
		t.Fatalf("candidates %+v", got)
	}
}

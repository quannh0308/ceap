package business

import (
	"context"
	"fmt"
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

package home

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"
)

var dsRead = regexp.MustCompile(`"ds_[a-z0-9_]+"`)

func assertPinned(t *testing.T, sql string) {
	t.Helper()
	reads := dsRead.FindAllStringIndex(sql, -1)
	if len(reads) == 0 {
		t.Fatalf("no table read in %s", sql)
	}
	for _, loc := range reads {
		if !regexp.MustCompile(`^ WHERE _dataset_version = \d+\)`).MatchString(sql[loc[1]:]) {
			t.Fatalf("unpinned read in %s", sql)
		}
	}
}

func TestCustomersSQLReadsPinnedVersionsAndPeople(t *testing.T) {
	f := BuildFamily(olistGroup(), nil)
	sql, ok := CustomersSQL(f)
	if !ok {
		t.Fatal("olist has buyers")
	}
	assertPinned(t, sql)
	for _, want := range []string{`"ds_olist_customers" WHERE _dataset_version = 2`, `u."customer_unique_id" p`, `"ds_olist_order_items" WHERE _dataset_version = 2`,
		`INTERVAL '90' DAY`, `CAST(NULL AS varchar) c`} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing %s in %s", want, sql)
		}
	}
}

func TestCustomersSQLUsesLinesAndContactInARetailTable(t *testing.T) {
	g := retailGroup()
	g.Tables[0].Columns = append(g.Tables[0].Columns, col("email", "string", 200, 1000, 10))
	sql, ok := CustomersSQL(BuildFamily(g, nil))
	if !ok {
		t.Fatal("retail has buyers")
	}
	assertPinned(t, sql)
	for _, want := range []string{`SELECT DISTINCT o."customer_id" p`, `CAST(o."email" AS varchar) c`, `* coalesce(try_cast("quantity" AS double), 1)`} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing %s in %s", want, sql)
		}
	}
	if _, ok := CustomersSQL(BuildFamily(paysimGroup(), nil)); ok {
		t.Fatal("paysim has no buyers")
	}
}

func TestReadCustomersCountsAndSegments(t *testing.T) {
	f := BuildFamily(olistGroup(), nil)
	rows := [][]string{{"_all", "96096", "2997", "9412", "27744", "17", "0"}, {"champions", "100", "0", "0", "0", "0", "0"}, {"at risk", "40", "0", "0", "0", "0", "0"}}
	c, err := ReadCustomers(f, "sql", rows)
	if err != nil {
		t.Fatal(err)
	}
	if c.People != 96096 || c.Repeat != 2997 || c.Active90 != 9412 || c.Active180 != 27744 || c.MaxOrders != 17 || c.Contactable != 0 {
		t.Fatalf("%+v", c)
	}
	if c.TopRegion != "SP" || math.Abs(c.TopShare-0.4198) > 0.0001 {
		t.Fatalf("region %s %f", c.TopRegion, c.TopShare)
	}
	if len(c.Segments) != 5 || c.Segments[0] != (Segment{"champions", 100}) || c.Segments[3] != (Segment{"at_risk", 40}) || c.Segments[4].People != 0 {
		t.Fatalf("segments %+v", c.Segments)
	}
	if c.Versions["olist_customers"] != 2 || c.SQL != "sql" {
		t.Fatalf("versions %v", c.Versions)
	}
}

func TestReadCustomersRejectsBadRows(t *testing.T) {
	f := BuildFamily(olistGroup(), nil)
	for _, rows := range [][][]string{{{"_all", "1"}}, {{"_all", "x", "1", "1", "1", "1", "1"}}} {
		if _, err := ReadCustomers(f, "", rows); !errors.Is(err, ErrBadCustomerRows) {
			t.Fatalf("rows %v err %v", rows, err)
		}
	}
}

func TestTopRegionHidesPersonalColumns(t *testing.T) {
	g := olistGroup()
	g.Tables[4].Notes.PII = append(g.Tables[4].Notes.PII, "customer_state")
	if region, _ := findTopRegion(BuildFamily(g, nil)); region != "" {
		t.Fatalf("personal region shown: %s", region)
	}
	if region, _ := findTopRegion(BuildFamily(retailGroup(), nil)); region != "United Kingdom" {
		t.Fatalf("retail region %s", region)
	}
}

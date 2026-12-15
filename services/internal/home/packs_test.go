package home

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/packs"
	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/dataset"
	cpacks "github.com/quannh0308/ceap/services/internal/packs"
)

const olistShopCopy = "testdata/olist-shop.json"

type shopSnapshot struct {
	Tags    []business.RoleTag
	Members map[string]string
	Shop    Shop
	Actions []string
	Home    Home
}

func snapshotOlist(t *testing.T, active []cpacks.Pack) shopSnapshot {
	t.Helper()
	x := olistFacts()
	x.Family.Tags = nil
	for _, tb := range x.Family.Group.Tables {
		x.Family.Tags = append(x.Family.Tags, business.RuleRoles(tb, active...)...)
	}
	s := shopSnapshot{Tags: x.Family.Tags, Members: map[string]string{}, Shop: x.Family.Shop, Home: BuildHome(x)}
	for _, m := range x.Family.Members {
		s.Members[m.Dataset] = m.Role
	}
	actions := SuggestActions(x)
	for i := range actions {
		s.Actions = append(s.Actions, actions[i].ID)
	}
	return s
}

func TestOlistWithTheShopPackEqualsTheStoredCopy(t *testing.T) {
	all, err := cpacks.Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := cpacks.Resolve(all, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := snapshotOlist(t, active)
	if diff := cmp.Diff(snapshotOlist(t, nil), got); diff != "" {
		t.Fatalf("the shop pack changed Olist:\n%s", diff)
	}
	raw, err := json.MarshalIndent(got, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("CEAP_UPDATE_COPY") == "1" {
		if err := os.WriteFile(olistShopCopy, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(olistShopCopy)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(string(want), string(raw)); diff != "" {
		t.Fatalf("Olist differs from the stored copy:\n%s", diff)
	}
}

func TestHashedPersonalColumnsAreNeverTheItemOrPersonKey(t *testing.T) {
	tb := business.Table{Dataset: "people", Rows: 1000, Key: []string{"id"}, Columns: []dataset.ColumnProfile{
		col("id", "string", 1000, 1000, 0), col("customer_email__h", "string", 990, 1000, 0), col("product_code__h", "string", 900, 1000, 0),
	}}
	if got := itemColumn(tb); got != "" {
		t.Fatalf("item column = %q", got)
	}
	if got := pick(tb, named(personName)); got != "" {
		t.Fatalf("person column = %q", got)
	}
}

func TestBankLineOneIsWrittenFromThePack(t *testing.T) {
	all, err := cpacks.Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := cpacks.Resolve(all, []string{"general@1.0.0", "bank@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	g := paysimGroup()
	g.Tables[0].Rows = 5000
	g.Tables[0].Columns = append(g.Tables[0].Columns, dataset.ColumnProfile{Name: "amount", Type: "double"},
		dataset.ColumnProfile{Name: "is_fraud", Type: "bigint", Mean: ptr(0.0114)})
	g.Tables[0].Columns[1].DistinctCount = 5000
	g.Packs = active
	if got := describeFamily(BuildFamily(g, nil)); got != "Payments: 5,000 transactions from 5,000 sender accounts, 57 marked as fraud (1.1%)." {
		t.Fatal(got)
	}
	g.Packs = nil
	if got := describeFamily(BuildFamily(g, nil)); got != "A dataset: 5,000 rows, in 1 table." {
		t.Fatal(got)
	}
}

func TestBankStatusColumnsTalkAboutTransactionsNotReviews(t *testing.T) {
	all, err := cpacks.Load(packs.Files)
	if err != nil {
		t.Fatal(err)
	}
	active, err := cpacks.Resolve(all, []string{"general@1.0.0", "bank@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	g := paysimGroup()
	g.Packs = active
	for _, c := range DescribeStatusColumns(BuildFamily(g, nil)) {
		if c.Name == "segment" || strings.Contains(c.Description, "review") {
			t.Fatalf("bank status column %+v", c)
		}
	}
	if got := DescribeStatusColumns(BuildFamily(olistGroup(), nil)); len(got) != len(StatusColumns) || got[2].Name != "segment" {
		t.Fatalf("shop status columns %+v", got)
	}
}

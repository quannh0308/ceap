package home

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestBuildFamilyGivesOlistTablesTheirRoles(t *testing.T) {
	f := BuildFamily(olistGroup(), nil)
	got := map[string]string{}
	for _, m := range f.Members {
		got[m.Dataset] = m.Role
	}
	want := map[string]string{"olist_orders_full": RoleOrders, "olist_order_items": RoleLines, "olist_products": RoleProducts,
		"olist_order_reviews": RoleReviews, "olist_customers": RoleCustomers}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if f.Name != "Olist" {
		t.Fatalf("name %q", f.Name)
	}
	s := f.Shop
	wantShop := Shop{Orders: "olist_orders_full", Lines: "olist_order_items", Products: "olist_products", People: "olist_customers",
		Reviews: "olist_order_reviews", OrderKey: "order_id", Status: "order_status", Done: "delivered", Buyer: "customer_id",
		OrderedAt: "order_purchase_timestamp", DeliveredAt: "order_delivered_customer_date", Item: "product_id", Amount: "price",
		PeopleKey: "customer_id", Person: "customer_unique_id", Region: "customer_state", Category: "product_category_name",
		Photos: "product_photos_qty", Score: "review_score"}
	if diff := cmp.Diff(wantShop, s); diff != "" {
		t.Fatal(diff)
	}
	if !s.HasItems() || !s.HasBuyers() {
		t.Fatal("olist has items and buyers")
	}
}

func TestBuildFamilyFindsLinesInARetailTable(t *testing.T) {
	f := BuildFamily(retailGroup(), nil)
	if f.Members[0].Role != RoleLines || f.Name != "Online retail full" {
		t.Fatalf("role %s name %q", f.Members[0].Role, f.Name)
	}
	s := f.Shop
	want := Shop{Lines: "online_retail_full", Item: "stock_code", OrderKey: "invoice", OrderedAt: "invoice_date", Amount: "unit_price",
		Quantity: "quantity", Buyer: "customer_id", Region: "country", Name: "description"}
	if diff := cmp.Diff(want, s); diff != "" {
		t.Fatal(diff)
	}
}

func TestARetailTableKeyedByItsItemStillHasBuyersAndProducts(t *testing.T) {
	x := copyFacts(t, "online_retail")
	s := x.Family.Shop
	if s.Lines != "online_retail" || s.Item != "stock_code" || s.OrderKey != "invoice" || s.Buyer != "customer_id" {
		t.Fatalf("shop %+v", s)
	}
	if _, ok := CustomersSQL(x.Family); !ok {
		t.Fatal("customers")
	}
	if _, ok := PlanRollup(x.Family); !ok {
		t.Fatal("products")
	}
}

func TestBuildFamilyWithoutItemsHasNoShop(t *testing.T) {
	f := BuildFamily(paysimGroup(), nil)
	if f.Shop.HasItems() || f.Members[0].Role != RoleOther {
		t.Fatalf("shop %+v role %s", f.Shop, f.Members[0].Role)
	}
	if _, ok := f.Member(RoleOrders); ok {
		t.Fatal("no orders table")
	}
	if f.Table("nope").Dataset != "" || f.Versions()["paysim"] != 1 {
		t.Fatal("table lookups")
	}
}

func TestClassifyByColumns(t *testing.T) {
	g := olistGroup()
	tests := []struct {
		name  string
		table int
		want  string
	}{
		{"orders", 0, RoleOrders}, {"lines", 1, RoleLines}, {"products", 2, RoleProducts}, {"reviews", 3, RoleReviews}, {"customers", 4, RoleCustomers},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := classifyByColumns(g.Tables[tt.table]); got != tt.want {
				t.Fatalf("got %s", got)
			}
		})
	}
	events := g.Tables[0]
	events.Key, events.Columns = nil, events.Columns[3:4]
	if classifyByColumns(events) != RoleEvents {
		t.Fatal("a table with time only is events")
	}
}

func TestCommonPrefix(t *testing.T) {
	if commonPrefix(nil) != "" || commonPrefix([]string{"ab_c", "ab_d"}) != "ab_" {
		t.Fatal("prefix")
	}
}

func TestPlaceTablesPutsEachTableInItsLargestFamily(t *testing.T) {
	got := PlaceTables(map[string][]string{
		"olist_orders_full": {"olist_customers", "olist_order_reviews", "olist_order_items", "olist_products"},
		"olist_products":    {"olist_order_items"},
		"olist_customers":   {"olist_orders_full", "olist_order_reviews", "olist_order_items", "olist_products"},
		"paysim":            nil,
	}, map[string]int{"olist_orders_full": 2}, nil)
	for _, id := range []string{"olist_orders_full", "olist_customers", "olist_order_items", "olist_products"} {
		if got[id] != (Placement{Main: "olist_orders_full", Name: "Olist"}) {
			t.Fatalf("%s placed %+v", id, got[id])
		}
	}
	if _, ok := got["paysim"]; ok {
		t.Fatal("a table with no links has no family")
	}
}

// On a fresh account the tables come in any order, and each table's own mining links what it found then. The family
// is every table linked to another, and its main table is the one that plays the main role, never the last upload.
func TestPlaceTablesPicksTheMainByRoleWhateverTheUploadOrder(t *testing.T) {
	roles := map[string]TableRole{
		"olist_orders":        {Time: true, Columns: []string{"order_id", "customer_id", "order_purchase_timestamp", "order_status"}},
		"olist_order_items":   {Time: true, Columns: []string{"order_id", "order_item_id", "product_id", "price", "shipping_limit_date"}},
		"olist_order_reviews": {Time: true, Columns: []string{"review_id", "order_id", "review_score", "review_creation_date"}},
		"olist_products":      {Columns: []string{"product_id", "product_category_name"}},
		"olist_customers":     {Columns: []string{"customer_id", "customer_unique_id", "customer_state"}},
		"telco_subscribers":   {Time: true, Label: true, Columns: []string{"subscriber_id", "signup_date", "churned", "plan"}},
		"telco_sessions":      {Time: true, Columns: []string{"session_id", "subscriber_id", "cell_id", "start_time"}},
		"telco_complaints":    {Time: true, Columns: []string{"complaint_id", "subscriber_id", "cell_id", "complaint_time"}},
		"telco_plans":         {Columns: []string{"plan", "monthly_fee"}},
		"telco_cells":         {Columns: []string{"cell_id", "site", "band"}},
	}
	got := PlaceTables(map[string][]string{
		"olist_customers":     nil,
		"olist_orders":        {"olist_order_items", "olist_order_reviews"},
		"olist_products":      {"olist_order_items", "olist_order_reviews", "olist_orders"},
		"olist_order_items":   {"olist_order_reviews", "olist_orders"},
		"olist_order_reviews": {"olist_order_items", "olist_orders", "olist_customers"},
		"telco_complaints":    {"telco_subscribers", "telco_sessions", "telco_plans"},
		"telco_subscribers":   {"telco_sessions", "telco_plans", "telco_complaints"},
		"telco_sessions":      {"telco_subscribers", "telco_plans", "telco_complaints", "telco_cells"},
		"telco_plans":         {"telco_subscribers", "telco_sessions", "telco_complaints"},
		"telco_cells":         nil,
	}, nil, roles)
	for id, main := range map[string]string{"olist_products": "olist_orders", "olist_customers": "olist_orders", "olist_order_items": "olist_orders",
		"telco_complaints": "telco_subscribers", "telco_cells": "telco_subscribers", "telco_plans": "telco_subscribers"} {
		if got[id].Main != main {
			t.Fatalf("%s placed in %+v, want %s", id, got[id], main)
		}
	}
	fin := PlaceTables(map[string][]string{"fin_disp": {"fin_account", "fin_trans", "fin_card"}, "fin_trans": {"fin_account"}},
		nil, map[string]TableRole{"fin_trans": {Time: true, Columns: []string{"pk", "account_id", "date"}}, "fin_disp": {Columns: []string{"pk", "account_id"}}})
	if fin["fin_trans"].Main != "fin_disp" {
		t.Fatalf("a table with time but no outcome and no rows pointed at took the lead: %+v", fin["fin_trans"])
	}
	if got["olist_orders"].Name != "Olist" || got["telco_cells"].Name != "Telco" {
		t.Fatalf("names %+v %+v", got["olist_orders"], got["telco_cells"])
	}
}

func TestAFraudFlagDoesNotMakeATableOfReviews(t *testing.T) {
	g := paysimGroup()
	flag := numCol("is_fraud", 2, 1000, 0)
	g.Tables[0].Columns = append(g.Tables[0].Columns, flag)
	if f := BuildFamily(g, nil); f.Members[0].Role == RoleReviews {
		t.Fatalf("paysim read as reviews: %+v", f.Members[0])
	}
}

func TestAFamilyNameUsesTheDisplayWords(t *testing.T) {
	if got := NameFamily("paysim", []string{"paysim"}); got != "PaySim" {
		t.Fatalf("name %q", got)
	}
	if got := NameFamily("bank_clients", []string{"bank_clients"}); got != "Bank clients" {
		t.Fatalf("name %q", got)
	}
}

func TestFinsAccountsLeadSinceTheOtherTablesNameThemByAccountID(t *testing.T) {
	fin := PlaceTables(map[string][]string{"fin_disp": {"fin_account", "fin_trans", "fin_card", "fin_client"}, "fin_trans": {"fin_account"}, "fin_loan": {"fin_account"}},
		nil, map[string]TableRole{"fin_trans": {Time: true, Columns: []string{"pk", "account_id", "date"}}, "fin_disp": {Columns: []string{"pk", "account_id", "client_id"}},
			"fin_account": {Time: true, Columns: []string{"pk", "date", "district_id"}}, "fin_loan": {Time: true, Columns: []string{"pk", "fk_account_account_id", "date"}},
			"fin_card": {Time: true, Columns: []string{"pk", "fk_disp_disp_id", "issued"}}})
	if fin["fin_disp"].Main != "fin_account" || fin["fin_trans"].Name != "Fin" {
		t.Fatalf("the accounts the other tables point at by account_id do not lead: %+v", fin["fin_disp"])
	}
}

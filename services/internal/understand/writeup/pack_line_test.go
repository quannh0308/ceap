package writeup

import "testing"

func TestOtherDataNamesThePackItsSummaryCardNames(t *testing.T) {
	in := &Inputs{Domain: Domain{State: DomainOther}, Pack: "bank"}
	if got := domainLine(in, true); got != "CEAP reads this with the Bank pack, from the data itself, and has no industry practice for it yet." {
		t.Fatalf("got %q", got)
	}
	in.PackConfirmed = true
	if got := domainLine(in, true); got != "CEAP reads this with the Bank pack, which you confirmed, and has no industry practice for it yet." {
		t.Fatalf("got %q", got)
	}
	in.Pack = ""
	if got := domainLine(in, true); got != "CEAP reads this as other data, so it uses no industry practice." {
		t.Fatalf("got %q", got)
	}
}

func TestTheMainTableNamesItsOwnDatesBesideItsRows(t *testing.T) {
	orders := Table{Name: "olist_orders_full", From: "2016-09-04", To: "2018-10-17"}
	items := Table{Name: "olist_order_items", From: "2016-09-19", To: "2020-04-09"}
	if got := mainRange(orders, []Table{orders, items}); got != monthRange("2016-09-04", "2018-10-17") {
		t.Fatalf("got %q", got)
	}
	if got := mainRange(Table{Name: "accounts"}, []Table{orders, items}); got != monthRange("2016-09-04", "2020-04-09") {
		t.Fatalf("got %q", got)
	}
}

// The subscribers signed up from Jul 2022 to Jan 2025, but their sessions and complaints run to Dec 2025: the range
// names the data about them. A table that does not point at the subscribers, such as the plans, does not count.
func TestTheRangeRunsOverTheFactsAboutTheMainTable(t *testing.T) {
	subscribers := Table{Name: "telco_subscribers", Key: "subscriber_id", Rows: 5000, From: "2022-07-17", To: "2025-01-01",
		Columns: []Column{{Name: "subscriber_id", Distinct: 5000}, {Name: "plan", Distinct: 3}}}
	sessions := Table{Name: "telco_sessions", From: "2025-01-01", To: "2025-12-31", Columns: []Column{{Name: "session_id"}, {Name: "subscriber_id"}}}
	plans := Table{Name: "telco_plans", From: "2019-01-01", To: "2026-06-30", Columns: []Column{{Name: "plan"}}}
	if got := mainRange(subscribers, []Table{subscribers, sessions, plans}); got != "Jul 2022 to Dec 2025" {
		t.Fatalf("got %q", got)
	}
}

func TestAPickedDomainWithNoRoleNamesNoRole(t *testing.T) {
	in := &Inputs{Domain: Domain{State: DomainPicked, Title: "system logs"}}
	if got := domainLine(in, true); got != "It reads this as system logs." {
		t.Fatalf("got %q", got)
	}
}

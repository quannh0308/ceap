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

func TestAPickedDomainWithNoRoleNamesNoRole(t *testing.T) {
	in := &Inputs{Domain: Domain{State: DomainPicked, Title: "system logs"}}
	if got := domainLine(in, true); got != "It reads this as system logs." {
		t.Fatalf("got %q", got)
	}
}

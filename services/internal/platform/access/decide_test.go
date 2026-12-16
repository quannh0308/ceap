package access_test

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func exampleDecider(now func() time.Time) (*orgtest.Mem, *access.Decider) {
	m := orgtest.Example()
	m.Owners["dataset|paysim"] = org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}
	m.Owners["dataset|olist_order_reviews"] = org.Owner{Kind: "dataset", ID: "olist_order_reviews", Unit: "u_care"}
	m.Owners["memo|fraud-memo"] = org.Owner{Kind: "memo", ID: "fraud-memo", Unit: "u_fraud"}
	m.Give("tuan", "u_orders", org.Scientist)
	m.Give("khoa", "u_retail", org.Viewer)
	m.Give("linh", org.RootUnit, org.Admin)
	return m, access.NewDecider(org.NewResolver(m, now), m, now)
}

func TestDecideAnswers404OutsideReachAnd403Inside(t *testing.T) {
	_, d := exampleDecider(nil)
	reviews, paysim := access.Object{Kind: "dataset", ID: "olist_order_reviews"}, access.Object{Kind: "dataset", ID: "paysim"}
	cases := []struct {
		who    string
		obj    access.Object
		right  org.Right
		allow  bool
		status int
	}{
		{"tuan", paysim, org.Read, false, http.StatusNotFound},
		{"tuan", access.Object{Kind: "memo", ID: "fraud-memo"}, org.Read, false, http.StatusNotFound},
		{"khoa", reviews, org.Read, true, 0},
		{"khoa", reviews, org.Build, false, http.StatusForbidden},
		{"linh", paysim, org.Administer, true, 0},
		{"linh", access.Object{Kind: "dataset", ID: "nothing"}, org.Read, false, http.StatusNotFound},
		{"nobody", reviews, org.Read, false, http.StatusNotFound},
	}
	for _, c := range cases {
		got, err := d.Decide(context.Background(), c.who, c.obj, c.right)
		if err != nil || got.Allow != c.allow || got.Status != c.status || got.ViaGrant {
			t.Errorf("%s %s %s: %+v %v", c.who, c.obj.ID, c.right, got, err)
		}
	}
}

func TestGrantToAUnitHoldsOnItsSubtree(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	m, d := exampleDecider(func() time.Time { return now })
	m.Grants = []org.Grant{
		{Kind: "dataset", ID: "olist_order_reviews", Unit: "u_payments", Level: "read", Expires: now.Add(24 * time.Hour)},
		{Kind: "dataset", ID: "paysim", Unit: "u_retail", Level: "use", Expires: now.Add(-time.Hour)},
	}
	m.Give("dao", "u_fraud", org.Scientist)
	ctx, reviews := context.Background(), access.Object{Kind: "dataset", ID: "olist_order_reviews"}
	got, err := d.Decide(ctx, "dao", reviews, org.Analyse)
	if err != nil || !got.Allow || !got.ViaGrant || got.Owner.ID != "u_care" {
		t.Fatalf("read grant to the parent unit: %+v %v", got, err)
	}
	if got, _ := d.Decide(ctx, "dao", reviews, access.Use); got.Allow || got.Status != http.StatusForbidden {
		t.Fatalf("a read grant gave use: %+v", got)
	}
	if got, _ := d.Decide(ctx, "dao", reviews, org.Build); got.Allow || got.Status != http.StatusForbidden {
		t.Fatalf("a grant gave build: %+v", got)
	}
	if got, _ := d.Decide(ctx, "tuan", access.Object{Kind: "dataset", ID: "paysim"}, org.Read); got.Allow || got.Status != http.StatusNotFound {
		t.Fatalf("an expired grant: %+v", got)
	}
	if got, _ := d.Decide(ctx, "tuan", access.Object{Kind: "dataset", ID: "olist_order_reviews"}, access.Use); got.Allow {
		t.Fatalf("a sibling team used a dataset: %+v", got)
	}
	m.Give("tuan", "u_care", org.Scientist)
	if got, _ := d.Decide(ctx, "tuan", access.Object{Kind: "dataset", ID: "olist_order_reviews"}, access.Use); got.Allow {
		t.Fatal("the role cache should hold for 60 s")
	}
}

func TestUseGrantGivesJobInput(t *testing.T) {
	m, d := exampleDecider(nil)
	m.Grants = []org.Grant{{Kind: "dataset", ID: "olist_order_reviews", Unit: "u_orders", Level: "read"}, {Kind: "dataset", ID: "olist_order_reviews", Unit: "u_retail", Level: "use"}}
	got, err := d.Decide(context.Background(), "tuan", access.Object{Kind: "dataset", ID: "olist_order_reviews"}, access.Use)
	if err != nil || !got.Allow || !got.ViaGrant {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestOwnerItemsAreReadOncePerMinuteAndErrorsPass(t *testing.T) {
	m, d := exampleDecider(nil)
	ctx, paysim := context.Background(), access.Object{Kind: "dataset", ID: "paysim"}
	if _, err := d.Decide(ctx, "linh", paysim, org.Read); err != nil {
		t.Fatal(err)
	}
	before := m.Reads
	if _, err := d.Decide(ctx, "linh", paysim, org.Read); err != nil || m.Reads != before {
		t.Fatalf("second decide read the store again: %d -> %d", before, m.Reads)
	}
	m.Fail = errors.New("boom")
	if _, err := d.Decide(ctx, "linh", access.Object{Kind: "model", ID: "fraud-risk"}, org.Read); err == nil {
		t.Fatal("want the read error")
	}
	if paysim.Key() != "DATASET#paysim" {
		t.Fatal(paysim.Key())
	}
}

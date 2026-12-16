package main

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func TestBackfillWritesTheMissingModelOwnersOnce(t *testing.T) {
	m := orgtest.Example()
	m.Owners["dataset|olist_orders_full"] = org.Owner{Kind: "dataset", ID: "olist_orders_full", Unit: "u_care"}
	m.Owners["program|review-request"] = org.Owner{Kind: "program", ID: "review-request", Unit: "u_orders"}
	m.Owners["model|kept@olist_orders_full"] = org.Owner{Kind: "model", ID: "kept@olist_orders_full", Unit: "u_root"}
	db := fakeTable{items: []item{
		{"pk": s("MODEL#repurchase@olist_orders_full"), "sk": s("VERSION#000001")},
		{"pk": s("MODEL#kept@olist_orders_full"), "sk": s("VERSION#000001")},
		{"pk": s("MODEL#response-propensity"), "sk": s("VERSION#000002"), "program": s("review-request")},
		{"pk": s("MODEL#fraud-risk"), "sk": s("COUNTER")},
	}}
	var out bytes.Buffer
	if err := backfillModels(context.Background(), &out, db, m, "t", false); err != nil {
		t.Fatal(err)
	}
	if m.Owners["model|repurchase@olist_orders_full"].Unit != "u_care" || m.Owners["model|response-propensity"].Unit != "u_orders" || m.Owners["model|kept@olist_orders_full"].Unit != "u_root" {
		t.Fatalf("owners %+v", m.Owners)
	}
	if _, ok := m.Owners["model|fraud-risk"]; ok || !strings.Contains(out.String(), "models with a version: 3, owner items written: 2") {
		t.Fatalf("out %s", out.String())
	}
	out.Reset()
	if err := backfillModels(context.Background(), &out, db, m, "t", false); err != nil || !strings.Contains(out.String(), "written: 0") {
		t.Fatalf("second run: %s %v", out.String(), err)
	}
}

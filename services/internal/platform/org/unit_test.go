package org_test

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

type brokenOwners struct{}

var errOwners = errors.New("boom")

func (brokenOwners) GetOwner(context.Context, string, string) (org.Owner, bool, error) {
	return org.Owner{}, false, errOwners
}

func TestUnitOfIsTheOwnerOrTheRoot(t *testing.T) {
	m := orgtest.Example()
	m.Owners["dataset|paysim"] = org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}
	if u, err := org.UnitOf(context.Background(), m, "dataset", "paysim"); err != nil || u != "u_fraud" {
		t.Fatalf("owned: %s %v", u, err)
	}
	if u, err := org.UnitOf(context.Background(), m, "program", "new-program"); err != nil || u != org.RootUnit {
		t.Fatalf("no owner item: %s %v", u, err)
	}
	if _, err := org.UnitOf(context.Background(), brokenOwners{}, "dataset", "x"); !errors.Is(err, errOwners) {
		t.Fatalf("err = %v", err)
	}
}

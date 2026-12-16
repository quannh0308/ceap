package org_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func newManager(m *orgtest.Mem) *org.Manager {
	return &org.Manager{Store: m, Resolver: org.NewResolver(m, nil), Now: time.Now}
}

func TestAddRenameRemoveFollowTheRules(t *testing.T) {
	m := orgtest.Example()
	m.Give("ana", org.RootUnit, org.Admin)
	mg, ctx := newManager(m), context.Background()
	u, err := mg.AddUnit(ctx, "ana", "u_care", "Returns desk", "branch office")
	if err != nil || u.ID != "u_returns_desk" || u.PathKey() != "/u_root/u_retail/u_care/u_returns_desk/" || u.Kind != "branch office" {
		t.Fatalf("add: %+v %v", u, err)
	}
	if _, err := mg.AddUnit(ctx, "ana", "u_care", "returns DESK", "team"); !errors.Is(err, org.ErrNameTaken) {
		t.Fatalf("sibling name: %v", err)
	}
	if u2, err := mg.AddUnit(ctx, "ana", "u_orders", "Returns desk", "team"); err != nil || u2.ID != "u_returns_desk_2" {
		t.Fatalf("same name under another parent: %+v %v", u2, err)
	}
	if _, err := mg.RenameUnit(ctx, "ana", "u_care", "Customer service", ""); err != nil || m.Units["u_care"].Name != "Customer service" || m.Units["u_care"].Kind != "team" {
		t.Fatalf("rename: %+v %v", m.Units["u_care"], err)
	}
	if err := mg.RemoveUnit(ctx, "ana", "u_care"); !errors.Is(err, org.ErrNotEmpty) {
		t.Fatalf("remove with a child: %v", err)
	}
	m.Owners["dataset|x"] = org.Owner{Kind: "dataset", ID: "x", Unit: "u_returns_desk_2"}
	if err := mg.RemoveUnit(ctx, "ana", "u_returns_desk_2"); !errors.Is(err, org.ErrNotEmpty) {
		t.Fatalf("remove with an object: %v", err)
	}
	if err := mg.RemoveUnit(ctx, "ana", "u_returns_desk"); err != nil {
		t.Fatalf("remove empty: %v", err)
	}
	if err := mg.RemoveUnit(ctx, "ana", org.RootUnit); !errors.Is(err, org.ErrNotEmpty) {
		t.Fatalf("remove root: %v", err)
	}
}

func TestLabelsAndDepth(t *testing.T) {
	tree := org.BuildTree(orgtest.Example().ListUnitsNow())
	cases := []struct{ name, kind string }{{"", "team"}, {"x", ""}, {strings.Repeat("a", 81), "team"}, {"x", strings.Repeat("k", 41)}}
	for _, c := range cases {
		var field *org.FieldError
		if _, err := tree.PlanAdd("u_care", c.name, c.kind); !errors.As(err, &field) {
			t.Errorf("%q %q: %v", c.name, c.kind, err)
		}
	}
	if _, err := tree.PlanAdd("u_care", "Any", strings.Repeat("k", 40)); err != nil {
		t.Fatalf("kind of 40: %v", err)
	}
	units, parent := orgtest.Example().ListUnitsNow(), "u_care"
	for depth := 4; depth <= 8; depth++ {
		u, err := org.BuildTree(units).PlanAdd(parent, fmt.Sprintf("L%d", depth), "level")
		if err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
		units, parent = append(units, u), u.ID
	}
	if _, err := org.BuildTree(units).PlanAdd(parent, "L9", "level"); !errors.Is(err, org.ErrTooDeep) {
		t.Fatalf("depth 9: %v", err)
	}
	if _, err := tree.PlanAdd("u_none", "x", "y"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("unknown parent: %v", err)
	}
}

func TestMoveRewritesOnlyUnitsInOneSaveAtTheNextRev(t *testing.T) {
	m := orgtest.Example()
	m.Give("ana", org.RootUnit, org.Admin)
	m.Owners["dataset|paysim"] = org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}
	mg, ctx := newManager(m), context.Background()
	u, err := mg.MoveUnit(ctx, "ana", "u_payments", "u_retail")
	if err != nil || u.PathKey() != "/u_root/u_retail/u_payments/" {
		t.Fatalf("move: %+v %v", u, err)
	}
	if f := m.Units["u_fraud"]; f.PathKey() != "/u_root/u_retail/u_payments/u_fraud/" || f.Rev != 2 || m.Owners["dataset|paysim"].Unit != "u_fraud" {
		t.Fatalf("subtree: %+v owner %+v", f, m.Owners["dataset|paysim"])
	}
	if _, err := mg.MoveUnit(ctx, "ana", "u_retail", "u_fraud"); err == nil {
		t.Fatal("a unit moved below itself")
	}
	if _, err := mg.MoveUnit(ctx, "ana", org.RootUnit, "u_retail"); err == nil {
		t.Fatal("the root moved")
	}
}

func TestMoveDuringAnotherChangeKeepsTheOldTree(t *testing.T) {
	m := orgtest.Example()
	tree := org.BuildTree(m.ListUnitsNow())
	moved, err := tree.PlanMove("u_payments", "u_retail")
	if err != nil {
		t.Fatal(err)
	}
	fraud := m.Units["u_fraud"]
	fraud.Rev = 5
	m.Units["u_fraud"] = fraud
	if err := m.SaveUnits(context.Background(), moved); !errors.Is(err, org.ErrConflict) {
		t.Fatalf("stale rev: %v", err)
	}
	if m.Units["u_payments"].PathKey() != "/u_root/u_payments/" {
		t.Fatal("half a move was written")
	}
}

func TestMoveOfMoreThan99UnitsIsRefused(t *testing.T) {
	m := orgtest.Example()
	for i := range 98 {
		id := fmt.Sprintf("u_f%d", i)
		m.Units[id] = org.Unit{ID: id, Org: org.DefaultOrg, Parent: "u_fraud", Path: []string{org.RootUnit, "u_payments", "u_fraud", id}, Name: id, Kind: "team", Rev: 1}
	}
	if _, err := org.BuildTree(m.ListUnitsNow()).PlanMove("u_payments", "u_retail"); !errors.Is(err, org.ErrMoveTooLarge) {
		t.Fatalf("100 units: %v", err)
	}
	if _, err := org.BuildTree(m.ListUnitsNow()).PlanMove("u_fraud", "u_retail"); err != nil {
		t.Fatalf("99 units: %v", err)
	}
}

func TestMoveKeepsDepthLimit(t *testing.T) {
	m := orgtest.Example()
	parent := "u_orders"
	for i := 4; i <= 8; i++ {
		id := fmt.Sprintf("u_d%d", i)
		p := m.Units[parent]
		m.Units[id] = org.Unit{ID: id, Org: org.DefaultOrg, Parent: parent, Path: append(append([]string{}, p.Path...), id), Name: id, Kind: "level", Rev: 1}
		parent = id
	}
	if _, err := org.BuildTree(m.ListUnitsNow()).PlanMove("u_retail", "u_fraud"); !errors.Is(err, org.ErrTooDeep) {
		t.Fatalf("too deep after move: %v", err)
	}
}

func TestTreeNamesAndAncestors(t *testing.T) {
	tree := org.BuildTree(orgtest.Example().ListUnitsNow())
	if got := tree.Names("u_care"); got != "Example Group > Retail > Customer care" {
		t.Fatal(got)
	}
	if a := tree.Ancestors("u_care"); len(a) != 2 || a[1].ID != "u_retail" {
		t.Fatalf("%+v", a)
	}
	if tree.Names("u_none") != "u_none" || tree.Subtree("u_none") != nil || tree.Ancestors("u_none") != nil || tree.Len() != 6 {
		t.Fatal("unknown unit")
	}
}

func TestSubtreeIsDepthFirst(t *testing.T) {
	tree := org.BuildTree(orgtest.Example().ListUnitsNow())
	ids := []string{}
	for _, u := range tree.Subtree(org.RootUnit) {
		ids = append(ids, u.ID)
	}
	if strings.Join(ids, " ") != "u_root u_payments u_fraud u_retail u_care u_orders" {
		t.Fatal(ids)
	}
}

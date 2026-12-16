package org_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

var moveAt = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

func census() org.Census {
	return org.Census{
		Objects: []org.ObjectRef{{Kind: "dataset", ID: "paysim"}, {Kind: "dataset", ID: "olist_orders"}, {Kind: "dataset", ID: "olist_reviews"},
			{Kind: "program", ID: "review-request"}, {Kind: "model", ID: "fraud-risk"}, {Kind: "memo", ID: "m1"}, {Kind: "report", ID: "r1"}, {Kind: "dataset", ID: "paysim"}},
		Catalog: []org.ObjectRef{{Kind: "dataset", ID: "paysim"}, {Kind: "program", ID: "review-request"}},
		Pool:    []org.PoolUser{{Sub: "s1", Email: "admin@example.com", Approver: true}, {Sub: "s2", Email: "tuan@example.com"}},
		Channels: map[string]org.Channel{
			"olist_orders":  {Kind: "webhook", URL: "https://hooks.example.com/a", SecretName: "ceap/dev/owner/olist_orders"},
			"olist_reviews": {Kind: "webhook", URL: "https://hooks.example.com/a", SecretName: "ceap/dev/owner/olist_reviews"},
		},
	}
}

func TestPlanGivesApproversAdminAndOthersScientist(t *testing.T) {
	p, err := org.PlanRootMove(census(), "Example Group", moveAt)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Owners) != 7 || p.Owners[0].Kind != "dataset" || p.Owners[0].Unit != org.RootUnit || p.Root.Name != "Example Group" {
		t.Fatalf("owners: %+v", p.Owners)
	}
	if len(p.Members) != 2 || p.Members[0].Role != org.Admin || p.Members[1].Role != org.Scientist || p.Admins[0] != "admin@example.com" || p.Scientists[0] != "tuan@example.com" {
		t.Fatalf("members: %+v", p.Members)
	}
	if p.RootChannel.Kind != "webhook" || len(p.Overrides) != 1 || !strings.HasPrefix(p.Overrides[0], "paysim: copy") {
		t.Fatalf("channel: %+v %v", p.RootChannel, p.Overrides)
	}
	if p.Org.HashKey != "default" {
		t.Fatalf("the organization does not keep the 39a key ceap/<stage>/personal-key: %q", p.Org.HashKey)
	}
	if def, _ := org.PlanRootMove(org.Census{Pool: []org.PoolUser{{Sub: "s1", Approver: true}}}, "", moveAt); def.Root.Name != "Your organization" || def.RootChannel.Kind != "copy" {
		t.Fatalf("defaults: %+v", def.Root)
	}
}

func TestPlanStopsWithNoAdminOrACatalogGap(t *testing.T) {
	c := census()
	c.Pool[0].Approver = false
	if _, err := org.PlanRootMove(c, "", moveAt); !errors.Is(err, org.ErrNoAdmin) {
		t.Fatalf("empty approvers: %v", err)
	}
	c = census()
	c.Catalog = append(c.Catalog, org.ObjectRef{Kind: "dataset", ID: "ghost"})
	if _, err := org.PlanRootMove(c, "", moveAt); !errors.Is(err, org.ErrCheckFailed) || !strings.Contains(err.Error(), "ghost") {
		t.Fatalf("catalog gap: %v", err)
	}
}

func TestMoveWritesOnceThenNothingAndLeavesTheStageInLog(t *testing.T) {
	m, ctx := orgtest.NewMem(), context.Background()
	m.Owners["memo|m1"] = org.Owner{Kind: "memo", ID: "m1", Unit: "u_other"}
	p, _ := org.PlanRootMove(census(), "Example Group", moveAt)
	got, err := org.ApplyRootMove(ctx, m, p)
	if err != nil {
		t.Fatal(err)
	}
	if got.Written["owner"] != 6 || got.Kept["owner"] != 1 || got.Written["member"] != 2 || got.Written["org"] != 1 || got.Written["mode"] != 1 || m.Enforce != org.ModeLog {
		t.Fatalf("first run: %+v", got)
	}
	if m.Owners["memo|m1"].Unit != "u_other" || m.Units[org.RootUnit].Channel() == nil || m.Units[org.RootUnit].Channel().Kind != "webhook" {
		t.Fatal("the move changed an existing record")
	}
	again, err := org.ApplyRootMove(ctx, m, p)
	if err != nil || len(again.Written) != 0 || again.Kept["owner"] != 7 || again.Kept["mode"] != 1 {
		t.Fatalf("second run: %+v %v", again, err)
	}
}

type dropOwner struct {
	*orgtest.Mem
	skip string
}

func (d dropOwner) PutOwner(ctx context.Context, o org.Owner) error {
	if o.ID == d.skip {
		return nil
	}
	return d.Mem.PutOwner(ctx, o)
}

func TestMissingOwnerItemFailsTheCheckBeforeTheOrganization(t *testing.T) {
	m := orgtest.NewMem()
	p, _ := org.PlanRootMove(census(), "Example Group", moveAt)
	_, err := org.ApplyRootMove(context.Background(), dropOwner{Mem: m, skip: "fraud-risk"}, p)
	if !errors.Is(err, org.ErrCheckFailed) || !strings.Contains(err.Error(), "model fraud-risk") {
		t.Fatalf("check: %v", err)
	}
	if len(m.Orgs) != 0 || m.Enforce != "" {
		t.Fatal("the organization was written before the check passed")
	}
	m.Fail = errors.New("boom")
	if err := org.CheckRootMove(context.Background(), m, p); err == nil {
		t.Fatal("want a read error")
	}
}

func TestRunApproverListsGetNoRole(t *testing.T) {
	c := census()
	p, _ := org.PlanRootMove(c, "", moveAt)
	for _, mb := range p.Members {
		if mb.Unit != org.RootUnit || mb.Role == org.Approver {
			t.Fatalf("%+v", mb)
		}
	}
	if len(org.ScientistLoses) != 3 {
		t.Fatal(org.ScientistLoses)
	}
}

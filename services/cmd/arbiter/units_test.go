package main

import (
	"context"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memSpend struct{ total float64 }

func (m *memSpend) ReadSpend(context.Context, string, time.Time) (float64, error) {
	return m.total, nil
}

func (m *memSpend) AddSpend(_ context.Context, _ string, _ time.Time, usd float64) error {
	m.total += usd
	return nil
}

func TestTheStrictestContactRuleOnTheProgramPathHolds(t *testing.T) {
	ctx := context.Background()
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	asks, retail := 2, m.Units["u_retail"]
	retail.SetLimits(org.Limits{AsksPerPerson30d: &asks, Quiet: &org.Quiet{From: 22, To: 6}})
	m.Units["u_retail"] = retail
	m.Owners["program|care-ask"] = org.Owner{Kind: "program", ID: "care-ask", Unit: "u_care"}
	rules := unitRules{owners: r, limiter: &org.Limiter{Resolver: org.NewResolver(m, nil), Budgets: r, Now: time.Now}}
	c, err := rules.contact(ctx, "care-ask")
	if err != nil || c.AsksPerPerson30d != 2 || c.AsksFrom != "u_retail" {
		t.Fatalf("contact %+v %v", c, err)
	}
	night := time.Date(2026, 12, 16, 23, 0, 0, 0, time.UTC)
	p := contactShares(c, arbiter.Pending{Action: store.Action{Channel: "email", PersonKey: "h1"}}, night)
	if !p.Quiet || len(p.Shares) != 1 || p.Shares[0].Cap != 2 {
		t.Fatalf("pending %+v", p)
	}
	if p := contactShares(c, arbiter.Pending{Action: store.Action{Channel: "webhook"}}, night); p.Quiet || len(p.Shares) != 0 {
		t.Fatalf("a webhook is no person: %+v", p)
	}
	s := unitSpend{SpendStore: &memSpend{}, rules: rules}
	if err := s.AddSpend(ctx, "care-ask", night, 0.25); err != nil {
		t.Fatal(err)
	}
	b, _ := r.ReadBudgets(ctx, []string{"u_root", "u_retail", "u_care"}, org.KindAI, time.Now().UTC().Format(org.MonthLayout))
	if b["u_root"].Spent != 0.25 || b["u_care"].Spent != 0.25 {
		t.Fatalf("spend %+v", b)
	}
	if err := rules.checkAI(ctx, "care-ask", 0.01); err != nil {
		t.Fatal(err)
	}
}

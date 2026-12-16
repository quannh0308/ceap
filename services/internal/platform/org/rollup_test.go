package org_test

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func exampleTree(t *testing.T) org.Tree {
	t.Helper()
	m := orgtest.Example()
	units := make([]org.Unit, 0, len(m.Units))
	for _, u := range m.Units {
		units = append(units, u)
	}
	return org.BuildTree(units)
}

func TestRollupEqualsTheOwnPartPlusTheSumOfTheChildren(t *testing.T) {
	tr := exampleTree(t)
	own := map[string]org.Figures{
		"u_orders":   {Members: 3, Datasets: 3, Rows: 245042, Models: 3},
		"u_care":     {Members: 2, Datasets: 2, Rows: 198665, Models: 1, Attention: 1},
		"u_retail":   {Members: 1},
		"u_fraud":    {Members: 2, Datasets: 1, Rows: 5000, Models: 1, MemosWaiting: 1},
		org.RootUnit: {Members: 2, MemosWaiting: 1},
	}
	got := org.Rollup(tr, org.RootUnit, own)
	for _, u := range tr.Subtree(org.RootUnit) {
		sum := own[u.ID]
		for _, c := range tr.Children(u.ID) {
			sum = sum.Add(got[c.ID])
		}
		if got[u.ID] != sum {
			t.Errorf("%s: %+v, want own plus children %+v", u.ID, got[u.ID], sum)
		}
	}
	if r := got[org.RootUnit]; r.Rows != 448707 || r.Datasets != 6 || r.Members != 10 || r.Models != 5 || r.Attention != 1 || r.MemosWaiting != 2 {
		t.Errorf("root: %+v", r)
	}
	if r := got["u_retail"]; r.Rows != 443707 || r.Members != 6 {
		t.Errorf("Retail: %+v", r)
	}
	if len(org.Rollup(tr, "u_care", own)) != 1 {
		t.Error("a rollup of a team holds only the team")
	}
}

func TestOwnSpendIsTheUnitSpendLessItsChildrenSpend(t *testing.T) {
	tr := exampleTree(t)
	items := map[string]float64{org.RootUnit: 84.2, "u_retail": 77.3, "u_orders": 48.1, "u_care": 29.2, "u_payments": 6.9, "u_fraud": 6.9}
	own := org.OwnSpend(tr, items)
	if own["u_orders"] != 48.1 || own["u_retail"] != 0 || own["u_payments"] != 0 || own[org.RootUnit] != 0 {
		t.Fatalf("own spend %v", own)
	}
	figures := map[string]org.Figures{}
	for id, v := range own {
		figures[id] = org.Figures{SpendUSD: v}
	}
	got := org.Rollup(tr, org.RootUnit, figures)
	for id, v := range items {
		if got[id].SpendUSD != v {
			t.Errorf("%s: %v, want the unit spend item %v", id, got[id].SpendUSD, v)
		}
	}
}

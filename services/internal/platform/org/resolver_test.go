package org_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func TestHighestRoleOnThePathWins(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Viewer)
	m.Give("linh", "u_retail", org.Approver)
	m.Give("linh", "u_fraud", org.Analyst)
	r, ctx := org.NewResolver(m, nil), context.Background()
	cases := []struct {
		unit string
		role org.Role
		from string
	}{{"u_care", org.Approver, "u_retail"}, {"u_fraud", org.Analyst, "u_fraud"}, {"u_payments", org.Viewer, org.RootUnit}}
	tree, _ := r.Tree(ctx)
	for _, c := range cases {
		u, _ := tree.Unit(c.unit)
		g, found, err := r.RoleOn(ctx, "linh", u)
		if err != nil || !found || g.Role != c.role || g.From.ID != c.from {
			t.Errorf("%s: %+v %v %v", c.unit, g, found, err)
		}
	}
}

func TestPrefixComparesWholeSegments(t *testing.T) {
	ret := org.Unit{ID: "u_ret", Path: []string{org.RootUnit, "u_ret"}}
	retail := org.Unit{ID: "u_retail", Path: []string{org.RootUnit, "u_retail"}}
	care := org.Unit{ID: "u_care", Path: []string{org.RootUnit, "u_retail", "u_care"}}
	if ret.Covers(retail) || ret.Covers(care) || !retail.Covers(care) || !retail.Covers(retail) || care.Covers(retail) {
		t.Fatal("prefix test matched part of an id")
	}
}

func TestRoleChangeHoldsWithin60Seconds(t *testing.T) {
	m := orgtest.Example()
	m.Give("tuan", "u_care", org.Scientist)
	c := &clock{now: time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)}
	r, ctx := org.NewResolver(m, c.Now), context.Background()
	tree, _ := r.Tree(ctx)
	care, _ := tree.Unit("u_care")
	if g, _, _ := r.RoleOn(ctx, "tuan", care); g.Role != org.Scientist {
		t.Fatalf("before: %+v", g)
	}
	delete(m.Members, "tuan|u_care")
	c.now = c.now.Add(59 * time.Second)
	if _, found, _ := r.RoleOn(ctx, "tuan", care); !found {
		t.Fatal("the cache should still hold at 59 s")
	}
	c.now = c.now.Add(2 * time.Second)
	if _, found, _ := r.RoleOn(ctx, "tuan", care); found {
		t.Fatal("a removed role held past 60 s")
	}
}

func TestResolverWithoutOrganizationOrSwitch(t *testing.T) {
	m, ctx := orgtest.NewMem(), context.Background()
	r := org.NewResolver(m, nil)
	if _, err := r.Tree(ctx); !errors.Is(err, org.ErrNotSetUp) {
		t.Fatalf("tree: %v", err)
	}
	if mode, err := r.Mode(ctx); err != nil || mode != org.ModeOff {
		t.Fatalf("mode: %v %v", mode, err)
	}
	m.Fail = errors.New("boom")
	r.Forget()
	if _, err := r.Mode(ctx); err == nil {
		t.Fatal("want a read error")
	}
	if _, err := r.Memberships(ctx, "x"); err == nil {
		t.Fatal("want a read error")
	}
	if _, err := r.Org(ctx); err == nil {
		t.Fatal("want a read error")
	}
}

func TestRolesAndRights(t *testing.T) {
	cases := []struct {
		role  org.Role
		right org.Right
		holds bool
	}{
		{org.Viewer, org.Read, true}, {org.Viewer, org.Analyse, false}, {org.Analyst, org.Analyse, true}, {org.Scientist, org.Build, true},
		{org.Scientist, org.Approve, false}, {org.Approver, org.Approve, true}, {org.Approver, org.Administer, false}, {org.Admin, org.Administer, true},
		{org.Role("owner"), org.Read, false}, {org.Admin, org.Right("fly"), false},
	}
	for _, c := range cases {
		if org.Holds(c.role, c.right) != c.holds {
			t.Errorf("%s %s", c.role, c.right)
		}
	}
	if _, ok := org.ParseRole("boss"); ok || org.LowestRole(org.Build) != org.Scientist {
		t.Fatal("parse role")
	}
	if _, ok := org.ParseMode("maybe"); ok {
		t.Fatal("parse mode")
	}
}

type trail struct{ entries []string }

func (s *trail) PutEntry(_ context.Context, _, _ string, body []byte, unit string, _ time.Time) error {
	s.entries = append(s.entries, unit+" "+string(body))
	return nil
}

func (s *trail) ListUnitEntries(context.Context, []string, string, int) (bodies [][]byte, last string, err error) {
	return nil, "", nil
}

func (s *trail) ListEntries(context.Context, string, string, int) (bodies [][]byte, last string, err error) {
	return nil, "", nil
}

func TestMembersAreChangedOnlyByAnAdminAndAudited(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	m.Give("mai", "u_care", org.Approver)
	m.Give("khoa", "u_retail", org.Viewer)
	m.People["tuan"] = org.Person{Sub: "tuan", Email: "tuan@example.com"}
	tr := &trail{}
	mg, ctx := newManager(m), context.Background()
	mg.Trail = audit.Trail{Store: tr, Account: "dev", Now: time.Now}
	if _, err := mg.SetMember(ctx, "mai", "u_care", "tuan", org.Scientist); !isForbidden(err, org.Administer) {
		t.Fatalf("approver set a role: %v", err)
	}
	mb, err := mg.SetMember(ctx, "linh", "u_care", "tuan", org.Scientist)
	if err != nil || mb.Email != "tuan@example.com" || mb.By != "linh" || mb.UnitName != "Customer care" {
		t.Fatalf("set: %+v %v", mb, err)
	}
	if _, err := mg.SetMember(ctx, "linh", "u_care", "nobody", org.Viewer); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("unknown person: %v", err)
	}
	if _, err := mg.SetMember(ctx, "linh", org.RootUnit, "linh", org.Viewer); !errors.Is(err, org.ErrLastAdmin) {
		t.Fatalf("last admin: %v", err)
	}
	if err := mg.RemoveMember(ctx, "linh", "u_care", "tuan"); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if err := mg.RemoveMember(ctx, "linh", "u_care", "tuan"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("remove twice: %v", err)
	}
	if len(tr.entries) != 2 || tr.entries[0][:6] != "u_care" {
		t.Fatalf("audit: %v", tr.entries)
	}
}

func isForbidden(err error, right org.Right) bool {
	var f *org.ForbiddenError
	return errors.As(err, &f) && f.Need == right
}

func TestUnitsShowReachAndNamesAbove(t *testing.T) {
	m := orgtest.Example()
	m.Give("mai", "u_care", org.Admin)
	m.Give("mai", "u_care", org.Admin)
	m.Give("tuan", "u_care", org.Scientist)
	mg, ctx := newManager(m), context.Background()
	_, views, err := mg.Units(ctx, "mai")
	if err != nil || len(views) != 3 {
		t.Fatalf("%+v %v", views, err)
	}
	if views[0].InReach || views[0].Members != 0 || views[1].ID != "u_retail" || views[1].InReach || !views[2].InReach || views[2].Members != 2 || views[2].Grip.Role != org.Admin {
		t.Fatalf("%+v", views)
	}
	if _, err := mg.Unit(ctx, "mai", "u_fraud"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("sibling team: %v", err)
	}
	if _, err := mg.AddUnit(ctx, "mai", "u_retail", "Returns", "team"); !isForbidden(err, org.Administer) {
		t.Fatalf("add above reach: %v", err)
	}
	if _, err := mg.AddUnit(ctx, "mai", "u_fraud", "Returns", "team"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("add outside reach: %v", err)
	}
	if _, err := mg.AddUnit(ctx, "", "u_care", "Returns", "team"); !errors.Is(err, org.ErrNoPerson) {
		t.Fatalf("no person: %v", err)
	}
}

func TestMembersListShowsRolesFromAbove(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	m.Give("khoa", "u_retail", org.Viewer)
	m.Give("mai", "u_care", org.Approver)
	mg, ctx := newManager(m), context.Background()
	list, err := mg.Members(ctx, "mai", "u_care")
	if err != nil || list.CanAdminister || len(list.People) != 0 || len(list.Items) != 3 {
		t.Fatalf("%+v %v", list, err)
	}
	if !list.Items[0].Inherited || list.Items[0].UnitName != "Example Group" || list.Items[2].Inherited {
		t.Fatalf("%+v", list.Items)
	}
	admin, err := mg.Members(ctx, "linh", "u_care")
	if err != nil || !admin.CanAdminister || len(admin.People) != 3 {
		t.Fatalf("%+v %v", admin, err)
	}
	if _, err := mg.Members(ctx, "khoa", "u_fraud"); !isForbidden(err, org.Read) && !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("fraud: %v", err)
	}
}

func TestMeRecordsThePersonOnceAndModeNeedsTheRoot(t *testing.T) {
	m := orgtest.Example()
	m.Give("linh", org.RootUnit, org.Admin)
	m.Give("mai", "u_care", org.Approver)
	mg, ctx := newManager(m), context.Background()
	roles, units, o, err := mg.Me(ctx, org.Person{Sub: "new", Email: "new@example.com"})
	if err != nil || len(roles) != 0 || len(units) != 0 || o.Name != "Example Group" || m.People["new"].Email != "new@example.com" {
		t.Fatalf("%v %v %v %v", roles, units, o, err)
	}
	if roles, _, _, _ := mg.Me(ctx, org.Person{Sub: "mai"}); len(roles) != 1 || roles[0].UnitName != "Customer care" {
		t.Fatalf("%+v", roles)
	}
	if _, _, _, err := mg.Me(ctx, org.Person{}); !errors.Is(err, org.ErrNoPerson) {
		t.Fatal(err)
	}
	if err := mg.SetMode(ctx, "mai", org.ModeOn); !isForbidden(err, org.Administer) {
		t.Fatalf("mode by a team approver: %v", err)
	}
	if err := mg.SetMode(ctx, "linh", org.ModeLog); err != nil {
		t.Fatal(err)
	}
	if mode, err := mg.Mode(ctx, "linh"); err != nil || mode != org.ModeLog {
		t.Fatalf("%v %v", mode, err)
	}
	empty := newManager(orgtest.NewMem())
	if roles, units, o, err := empty.Me(ctx, org.Person{Sub: "x"}); err != nil || o != nil || len(roles)+len(units) != 0 {
		t.Fatal("a stage with no organization")
	}
}

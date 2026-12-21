package org_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

var now = time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)

func newRecords(t *testing.T) (*org.Manager, *orgtest.Records) {
	t.Helper()
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	m.Give("root", org.RootUnit, org.Admin)
	m.Give("care_admin", "u_care", org.Admin)
	m.Give("fraud_admin", "u_fraud", org.Admin)
	m.Give("care_approver", "u_care", org.Approver)
	m.Give("care_analyst", "u_care", org.Analyst)
	m.Give("retail_approver", "u_retail", org.Approver)
	m.Owners["dataset|reviews"] = org.Owner{Kind: "dataset", ID: "reviews", Unit: "u_care"}
	m.Owners["dataset|paysim"] = org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}
	return &org.Manager{Store: m, Records: r, Resolver: org.NewResolver(m, nil), Now: func() time.Time { return now }}, r
}

func TestMoveNeedsAdministerOnBothUnits(t *testing.T) {
	ctx := context.Background()
	m, r := newRecords(t)
	var forbidden *org.ForbiddenError
	if _, err := m.MoveObject(ctx, "care_admin", "dataset", "reviews", "u_retail"); !errors.As(err, &forbidden) || forbidden.Unit != "u_retail" {
		t.Fatalf("an admin of one unit only: %v", err)
	}
	if _, err := m.MoveObject(ctx, "care_admin", "dataset", "reviews", "u_fraud"); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("a unit outside reach: %v", err)
	}
	moved, err := m.MoveObject(ctx, "root", "dataset", "reviews", "u_orders")
	if err != nil || moved.Unit != "u_orders" || r.Owners["dataset|reviews"].Unit != "u_orders" {
		t.Fatalf("root admin move: %+v %v", moved, err)
	}
	if _, err := m.MoveObject(ctx, "root", "space", "reviews", "u_orders"); err == nil {
		t.Fatal("unknown kind must fail")
	}
}

func TestStewardMustHoldARoleOnTheOwningUnit(t *testing.T) {
	ctx := context.Background()
	m, r := newRecords(t)
	if _, err := m.SetSteward(ctx, "care_admin", "reviews", "fraud_admin"); err == nil {
		t.Fatal("a person of another unit cannot be steward")
	}
	if _, err := m.SetSteward(ctx, "care_admin", "reviews", "care_analyst"); err != nil || r.Owners["dataset|reviews"].Steward != "care_analyst" {
		t.Fatalf("steward: %v", err)
	}
	if _, err := m.SetSteward(ctx, "care_analyst", "reviews", ""); err == nil {
		t.Fatal("an analyst cannot change the steward")
	}
}

func TestGrantDefaultsAndRefusals(t *testing.T) {
	ctx := context.Background()
	m, _ := newRecords(t)
	g, err := m.Grant(ctx, "fraud_admin", org.GrantInput{Kind: "dataset", ID: "paysim", Unit: "u_orders"})
	if err != nil || g.Level != org.GrantRead || !g.Expires.Equal(now.AddDate(0, 0, 90)) || g.UnitName != "Orders and delivery" {
		t.Fatalf("default grant: %+v %v", g, err)
	}
	for _, level := range []string{"build", "approve", "administer"} {
		if _, err := m.Grant(ctx, "fraud_admin", org.GrantInput{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: level}); err == nil {
			t.Fatalf("level %s must be refused", level)
		}
	}
	if _, err := m.Grant(ctx, "fraud_admin", org.GrantInput{Kind: "dataset", ID: "paysim", Unit: "u_orders", Expires: now.AddDate(0, 0, 91)}); err == nil {
		t.Fatal("more than 90 days must be refused")
	}
	if _, err := m.Grant(ctx, "care_admin", org.GrantInput{Kind: "dataset", ID: "paysim", Unit: "u_care"}); err == nil {
		t.Fatal("only an admin of the owning unit grants")
	}
	given, err := m.Owned(ctx, "fraud_admin", "u_fraud")
	if err != nil || len(given) != 1 || len(given[0].Grants) != 1 {
		t.Fatalf("given: %+v %v", given, err)
	}
	got, err := m.Received(ctx, "root", "u_orders")
	if err != nil || len(got) != 1 || got[0].OwnerOf != "Fraud" {
		t.Fatalf("received: %+v %v", got, err)
	}
	if err := m.Revoke(ctx, "care_admin", "dataset", "paysim", "u_orders"); err == nil {
		t.Fatal("only an admin of the owning unit revokes")
	}
	if err := m.Revoke(ctx, "fraud_admin", "dataset", "paysim", "u_orders"); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.ObjectGrants(ctx, "dataset", "paysim"); len(got) != 0 {
		t.Fatalf("after revoke: %+v", got)
	}
}

func TestSweepWarnsSevenDaysBeforeAndDeletesAfterExpiry(t *testing.T) {
	ctx := context.Background()
	m, r := newRecords(t)
	r.Grants = []org.Grant{
		{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "read", Expires: now.AddDate(0, 0, 6)},
		{Kind: "dataset", ID: "paysim", Unit: "u_care", Level: "use", Expires: now.Add(-time.Minute)},
		{Kind: "dataset", ID: "paysim", Unit: "u_retail", Level: "read", Expires: now.AddDate(0, 0, 30)},
	}
	res, err := m.SweepGrants(ctx)
	if err != nil || res.Warned != 1 || res.Expired != 1 {
		t.Fatalf("sweep: %+v %v", res, err)
	}
	if len(r.Grants) != 2 || len(r.Notices) != 2 || r.Notices[0].Unit != "u_fraud" || r.Notices[1].Unit != "u_orders" {
		t.Fatalf("grants %+v notices %+v", r.Grants, r.Notices)
	}
	if res, _ := m.SweepGrants(ctx); res.Warned != 0 {
		t.Fatal("a second sweep must not warn twice")
	}
}

func TestInboxFollowsTheDatasetAndAnswersAreAudited(t *testing.T) {
	ctx := context.Background()
	m, r := newRecords(t)
	if err := m.AddRequest(ctx, org.InboxItem{Dataset: "reviews", NeedID: "n1", What: "review text", By: "x"}); err != nil {
		t.Fatal(err)
	}
	for sub, want := range map[string]int{"care_approver": 1, "retail_approver": 1, "root": 1, "care_analyst": 0, "fraud_admin": 0} {
		v, err := m.Inbox(ctx, sub)
		if err != nil || len(v.Requests) != want {
			t.Fatalf("%s sees %d requests, want %d: %v", sub, len(v.Requests), want, err)
		}
	}
	if _, err := m.SetSteward(ctx, "care_admin", "reviews", "care_analyst"); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.Inbox(ctx, "care_analyst"); len(v.Requests) != 1 || !v.Requests[0].Steward {
		t.Fatalf("steward inbox: %+v", v)
	}
	if _, err := m.MoveObject(ctx, "root", "dataset", "reviews", "u_fraud"); err != nil {
		t.Fatal(err)
	}
	if v, _ := m.Inbox(ctx, "care_approver"); len(v.Requests) != 0 {
		t.Fatal("after the move the old approvers no longer see it")
	}
	if v, _ := m.Inbox(ctx, "fraud_admin"); len(v.Requests) != 1 {
		t.Fatal("after the move the new approvers see it")
	}
	if err := m.CheckAnswer(ctx, "care_approver", "reviews"); err == nil {
		t.Fatal("an approver of the old unit cannot answer")
	}
	if err := m.CheckAnswer(ctx, "fraud_admin", "reviews"); err != nil {
		t.Fatal(err)
	}
	it, err := m.CloseRequest(ctx, "fraud_admin", "reviews", "n1", "accepted")
	if err != nil || it.AnsweredBy != "fraud_admin" || r.Inbox["reviews"][0].Status != "accepted" {
		t.Fatalf("close: %+v %v", it, err)
	}
}

func TestNearestChannelHoldsOnTheSubtree(t *testing.T) {
	ctx := context.Background()
	m, _ := newRecords(t)
	if _, err := m.SetChannel(ctx, "root", "u_retail", &org.Channel{Kind: "hand_off"}); err != nil {
		t.Fatal(err)
	}
	ch, from, err := m.NearestChannel(ctx, "reviews")
	if err != nil || ch == nil || ch.Kind != "hand_off" || from.ID != "u_retail" {
		t.Fatalf("nearest: %+v %+v %v", ch, from, err)
	}
	if ch, _, _ := m.NearestChannel(ctx, "paysim"); ch != nil {
		t.Fatal("Fraud has no channel on its path")
	}
}

func ptr[T any](v T) *T { return &v }

func setLimits(t *testing.T, m *org.Manager, unit string, l org.Limits) error {
	t.Helper()
	_, err := m.SetLimits(context.Background(), "root", unit, l)
	return err
}

func TestChildLimitNeverAboveParent(t *testing.T) {
	m, _ := newRecords(t)
	if err := setLimits(t, m, "u_retail", org.Limits{GlueUSDMonth: ptr(10.0), AsksPerPerson30d: ptr(4), Quiet: &org.Quiet{From: 21, To: 7}}); err != nil {
		t.Fatal(err)
	}
	cases := []org.Limits{
		{GlueUSDMonth: ptr(11.0)},
		{AsksPerPerson30d: ptr(5)},
		{Quiet: &org.Quiet{From: 22, To: 7}},
	}
	for i, l := range cases {
		if err := setLimits(t, m, "u_care", l); err == nil {
			t.Fatalf("case %d must be refused", i)
		}
	}
	if err := setLimits(t, m, "u_care", org.Limits{GlueUSDMonth: ptr(4.0), AsksPerPerson30d: ptr(2), Quiet: &org.Quiet{From: 20, To: 8}}); err != nil {
		t.Fatal(err)
	}
	if err := setLimits(t, m, "u_retail", org.Limits{GlueUSDMonth: ptr(3.0)}); err == nil {
		t.Fatal("a parent below its child must be refused")
	}
	tree, _ := m.Resolver.Tree(context.Background())
	c := org.EffectiveContact(tree, "u_care")
	if c.AsksPerPerson30d != 2 || !c.Quiet[20] || !c.Quiet[7] || c.Quiet[8] {
		t.Fatalf("strictest rule: %+v", c)
	}
}

func newLimiter(t *testing.T) (*org.Manager, *orgtest.Records, *org.Limiter) {
	t.Helper()
	m, r := newRecords(t)
	if err := setLimits(t, m, "u_retail", org.Limits{GlueUSDMonth: ptr(1.0)}); err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	l := &org.Limiter{Resolver: m.Resolver, Budgets: r, Now: func() time.Time { return now }, NewID: func() string { return fmt.Sprint("r", n.Add(1)) }}
	return m, r, l
}

func startTwice(l *org.Limiter) ([]string, []error) {
	var wg sync.WaitGroup
	ids, errs := make([]string, 2), make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids[i], errs[i] = l.CheckStart(context.Background(), "u_care", org.KindGlue, 0.8, now.Add(time.Hour))
		}()
	}
	wg.Wait()
	return ids, errs
}

func TestTwoParallelGlueStartsAtALimitPassOnce(t *testing.T) {
	_, r, l := newLimiter(t)
	ids, errs := startTwice(l)
	var limit *org.LimitError
	passed := 0
	for i := range 2 {
		if errs[i] == nil {
			passed++
		} else if !errors.As(errs[i], &limit) || limit.Unit != "u_retail" {
			t.Fatalf("refusal must name Retail: %v", errs[i])
		}
	}
	b, _ := r.ReadBudgets(context.Background(), []string{"u_root", "u_retail", "u_care"}, org.KindGlue, "2026-12")
	if passed != 1 || ids[0]+ids[1] == "" || b["u_root"].Reserved != 0.8 || b["u_care"].Reserved != 0.8 {
		t.Fatalf("passed %d, reserved on the path %+v", passed, b)
	}
}

func TestTheEndMovesRealCostToSpentAndTheSweepReleasesALostReservation(t *testing.T) {
	ctx := context.Background()
	m, r, l := newLimiter(t)
	id, err := l.CheckStart(ctx, "u_care", org.KindGlue, 0.8, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Settle(ctx, id, 0.1); err != nil {
		t.Fatal(err)
	}
	b, _ := r.ReadBudgets(ctx, []string{"u_retail"}, org.KindGlue, "2026-12")
	if b["u_retail"].Reserved != 0 || b["u_retail"].Spent != 0.1 {
		t.Fatalf("settled: %+v", b)
	}
	if _, err := l.CheckStart(ctx, "u_care", org.KindGlue, 0.8, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, err := l.ReleaseLost(ctx); err != nil || got != 1 {
		t.Fatalf("sweep released %d: %v", got, err)
	}
	if err := l.AddSpend(ctx, "u_orders", org.KindAI, 0.5); err != nil {
		t.Fatal(err)
	}
	if err := setLimits(t, m, "u_retail", org.Limits{GlueUSDMonth: ptr(1.0), AIUSDMonth: ptr(0.6)}); err != nil {
		t.Fatal(err)
	}
	var limit *org.LimitError
	if _, err := l.CheckStart(ctx, "u_care", org.KindAI, 0.2, time.Time{}); !errors.As(err, &limit) || limit.Kind != org.KindAI {
		t.Fatalf("AI check: %v", err)
	}
}

func TestATeamWithNoLimitOnItsPathFallsBackToTheStageLimit(t *testing.T) {
	ctx := context.Background()
	_, r, l := newLimiter(t)
	l.StageGlueUSD = 1.0
	if _, err := l.CheckStart(ctx, "u_fraud", org.KindGlue, 0.8, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	var limit *org.LimitError
	_, err := l.CheckStart(ctx, "u_fraud", org.KindGlue, 0.3, now.Add(time.Hour))
	if !errors.As(err, &limit) || limit.Unit != org.RootUnit || limit.Limit != 1.0 || limit.Used != 0.8 || limit.Estimate != 0.3 {
		t.Fatalf("the stage limit on the root: %v %+v", err, limit)
	}
	if _, err := l.CheckStart(ctx, "u_care", org.KindGlue, 0.15, now.Add(time.Hour)); err != nil {
		t.Fatalf("Retail sets its own limit, so the stage limit does not hold on Care: %v", err)
	}
	b, _ := r.ReadBudgets(ctx, []string{org.RootUnit}, org.KindGlue, "2026-12")
	if math.Abs(b[org.RootUnit].Reserved-0.95) > 1e-9 {
		t.Fatalf("root %+v", b)
	}
}

func TestAStageWithNoUnitsHoldsGlueToTheStageLimit(t *testing.T) {
	ctx := context.Background()
	m := orgtest.NewMem()
	r := orgtest.NewRecords(m)
	l := &org.Limiter{Resolver: org.NewResolver(m, nil), Budgets: r, Now: func() time.Time { return now }, NewID: func() string { return "r1" }}
	if id, err := l.CheckStart(ctx, "", org.KindGlue, 5, now.Add(time.Hour)); err != nil || id != "" {
		t.Fatalf("no stage limit set keeps the old pass: %q %v", id, err)
	}
	l.StageGlueUSD = 2
	var limit *org.LimitError
	if _, err := l.CheckStart(ctx, "", org.KindGlue, 5, now.Add(time.Hour)); !errors.As(err, &limit) || limit.UnitName != org.StageUnitName {
		t.Fatalf("refused on the stage: %v", err)
	}
	if !strings.Contains(limit.Error(), "Data jobs budget of this stage") || !strings.Contains(limit.Error(), "may cost 5.00 USD") {
		t.Fatalf("message %q", limit.Error())
	}
	if id, err := l.CheckStart(ctx, "", org.KindGlue, 1.5, now.Add(time.Hour)); err != nil || id != "r1" {
		t.Fatalf("under the stage limit: %q %v", id, err)
	}
	if _, err := l.CheckStart(ctx, "", org.KindAI, 99, time.Time{}); err != nil {
		t.Fatalf("AI is not held by the stage data jobs limit: %v", err)
	}
}

func TestAnAthenaRunReservesUnderItsOwnKindWithinTheStageLimit(t *testing.T) {
	ctx := context.Background()
	m := orgtest.NewMem()
	r := orgtest.NewRecords(m)
	l := &org.Limiter{Resolver: org.NewResolver(m, nil), Budgets: r, Now: func() time.Time { return now }, NewID: func() string { return "a1" }, StageGlueUSD: 1}
	if id, err := l.CheckStart(ctx, "", org.KindAthena, 0.01, now.Add(time.Minute)); err != nil || id != "a1" {
		t.Fatalf("reserve %q %v", id, err)
	}
	b, _ := r.ReadBudgets(ctx, []string{org.RootUnit}, org.KindAthena, "2026-12")
	g, _ := r.ReadBudgets(ctx, []string{org.RootUnit}, org.KindGlue, "2026-12")
	if b[org.RootUnit].Reserved != 0.01 || g[org.RootUnit].Reserved != 0 {
		t.Fatalf("athena %+v glue %+v", b, g)
	}
	var limit *org.LimitError
	if _, err := l.CheckStart(ctx, "", org.KindAthena, 2, now.Add(time.Minute)); !errors.As(err, &limit) || !strings.Contains(limit.Error(), "Athena budget") {
		t.Fatalf("over the stage limit: %v", err)
	}
}

func TestASmallEstimateNeverReadsAsZero(t *testing.T) {
	e := &org.LimitError{Kind: org.KindGlue, UnitName: "Fraud", Used: 0.010267, Limit: 0, Estimate: 0.0001}
	if got := e.Error(); got != "the Data jobs budget of Fraud has 0.01 USD of 0.00 USD used this month and this job may cost under 0.01 USD; an admin of Fraud can raise it" {
		t.Fatalf("message %q", got)
	}
}

func TestGlueRunUSDCountsWorkersDPUAndTimeout(t *testing.T) {
	if got := org.GlueRunUSD("G.1X", 2, 30*time.Minute); got != 0.44 {
		t.Fatalf("2 G.1X for 30 minutes: %v", got)
	}
	if got := org.GlueRunUSD("G.2X", 10, 2*time.Hour); got != 17.6 {
		t.Fatalf("10 G.2X for 2 hours: %v", got)
	}
	if got := org.GlueRunUSD("", 1, time.Hour); got != 0.44 {
		t.Fatalf("unknown type counts 1 DPU: %v", got)
	}
	if org.DPUHourUSD("FLEX") != 0.29 || org.DPUHourUSD("STANDARD") != 0.44 || org.DPUHourUSD("") != 0.44 {
		t.Fatal("Flex is 0.29 per DPU hour, any other class 0.44")
	}
}

func TestASecondSendOfAnOpenRequestAddsNoItem(t *testing.T) {
	m, r := newRecords(t)
	for range 2 {
		if err := m.AddRequest(context.Background(), org.InboxItem{Dataset: "reviews", NeedID: "n1", What: "review text", By: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if len(r.Inbox["reviews"]) != 1 {
		t.Fatalf("inbox %+v", r.Inbox)
	}
}

func TestTwoGrantsOfOneObjectGiveTheOwnerTwoNotices(t *testing.T) {
	m, r := newRecords(t)
	r.Grants = []org.Grant{
		{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "read", Expires: now.AddDate(0, 0, 2)},
		{Kind: "dataset", ID: "paysim", Unit: "u_care", Level: "read", Expires: now.AddDate(0, 0, 3)},
	}
	if _, err := m.SweepGrants(context.Background()); err != nil {
		t.Fatal(err)
	}
	keys := map[string]bool{}
	for _, n := range r.Notices {
		keys[n.Unit+n.Key] = true
	}
	if len(keys) != 4 {
		t.Fatalf("notices %+v", r.Notices)
	}
}

func TestAnAdminOfBothUnitsSeesOneNoticePerGrantAndNoneForAnEndedGrant(t *testing.T) {
	ctx := context.Background()
	m, r := newRecords(t)
	r.Grants = []org.Grant{
		{Kind: "dataset", ID: "paysim", Unit: "u_orders", Level: "read", Expires: now.AddDate(0, 0, 2)},
		{Kind: "dataset", ID: "paysim", Unit: "u_care", Level: "read", Expires: now.AddDate(0, 0, 3)},
	}
	if _, err := m.SweepGrants(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := m.Inbox(ctx, "root"); err != nil || len(got.Notices) != 2 {
		t.Fatalf("root sees %+v: %v", got.Notices, err)
	}
	r.Grants = slices.DeleteFunc(r.Grants, func(g org.Grant) bool { return g.Unit == "u_orders" })
	if got, err := m.Inbox(ctx, "root"); err != nil || len(got.Notices) != 1 || !strings.Contains(got.Notices[0].Text, "Customer care") {
		t.Fatalf("after the Orders grant ended: %+v: %v", got.Notices, err)
	}
}

func TestExperimentCapsHoldTheirBounds(t *testing.T) {
	m, _ := newRecords(t)
	for _, l := range []org.Limits{{ExperimentUSD: ptr(20.01)}, {ExperimentUSD: ptr(0.0)}, {ExperimentTrials: ptr(9)}, {ExperimentTrials: ptr(0)}} {
		var fe *org.FieldError
		if err := setLimits(t, m, "u_retail", l); !errors.As(err, &fe) {
			t.Fatalf("%+v: %v", l, err)
		}
	}
	if err := setLimits(t, m, "u_retail", org.Limits{ExperimentUSD: ptr(20.0), ExperimentTrials: ptr(1)}); err != nil {
		t.Fatal(err)
	}
}

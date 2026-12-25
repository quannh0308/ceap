package gate_test

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

type costs struct {
	estimates map[string]float64
	actuals   map[string]float64
	refusals  []gate.BudgetRefused
	fail      error
	last      gate.Actual
}

func (c *costs) RecordEstimate(_ context.Context, pk, sk, step, _ string, usd float64, _ time.Time) error {
	if c.fail != nil {
		return c.fail
	}
	c.estimates[pk+sk+step] = usd
	return nil
}

func (c *costs) RecordActual(_ context.Context, pk, sk, step string, a gate.Actual) error {
	c.actuals[pk+sk+step] = a.USD
	c.last = a
	return nil
}

func (c *costs) RecordRefusal(_ context.Context, _, _ string, r gate.BudgetRefused, _ time.Time) error {
	c.refusals = append(c.refusals, r)
	return c.fail
}

func setUp(t *testing.T, stage float64) (gate.Gate, *orgtest.Records, *costs) {
	t.Helper()
	m := orgtest.Example()
	r := orgtest.NewRecords(m)
	u := m.Units["u_payments"]
	u.SetLimits(org.Limits{GlueUSDMonth: ptr(0.3)})
	m.Units["u_payments"] = u
	c := &costs{estimates: map[string]float64{}, actuals: map[string]float64{}}
	l := &org.Limiter{Resolver: org.NewResolver(m, nil), Budgets: r, Now: func() time.Time { return now }, NewID: func() string { return "res1" }, StageGlueUSD: stage}
	return gate.Gate{Limits: l, Costs: c, Now: func() time.Time { return now }}, r, c
}

func ptr(v float64) *float64 { return &v }

var ingest = gate.Request{Unit: "u_fraud", Job: "ceap-dev-ingest", Step: "the ingest", WorkerType: "G.1X", Workers: 2, TimeoutMinutes: 30,
	Record: &gate.Record{PK: "DATASET#tlc", SK: "VERSION#000001"}}

func TestAStateMachineStartedIngestOverItsUnitLimitStartsNothing(t *testing.T) {
	g, r, c := setUp(t, 20)
	_, err := g.Handle(context.Background(), ingest)
	var refused *gate.BudgetRefused
	if !errors.As(err, &refused) || refused.Unit != "u_payments" || refused.Limit != 0.3 || refused.Estimate != 0.44 {
		t.Fatalf("refused: %v %+v", err, refused)
	}
	if reflect.TypeOf(err).Elem().Name() != "BudgetRefused" || !strings.HasPrefix(err.Error(), "the ingest did not start: the Data jobs budget of Payments") {
		t.Fatalf("the state machines catch the error by its type name: %T %q", err, err)
	}
	if len(c.refusals) != 1 || len(r.Reservations) != 0 {
		t.Fatalf("refusal recorded %+v, reservations %+v", c.refusals, r.Reservations)
	}
}

func TestARunUnderItsLimitReservesItsOwnWorkersAndTimeout(t *testing.T) {
	g, r, c := setUp(t, 20)
	req := ingest
	req.Unit, req.Workers, req.TimeoutMinutes = "u_care", 4, 60
	got, err := g.Handle(context.Background(), req)
	if err != nil || got.Reservation != "res1" || got.USD != 1.76 {
		t.Fatalf("%+v %v", got, err)
	}
	if c.estimates["DATASET#tlcVERSION#000001the ingest"] != 1.76 || r.Reservations["res1"].Until != now.Add(time.Hour) {
		t.Fatalf("estimate %+v reservation %+v", c.estimates, r.Reservations)
	}
	if _, err := g.Handle(context.Background(), gate.Request{Op: gate.OpSettle, Reservation: "res1", Cost: 0.2, Step: "the ingest", Record: req.Record}); err != nil {
		t.Fatal(err)
	}
	b, _ := r.ReadBudgets(context.Background(), []string{"u_care"}, org.KindGlue, "2026-12")
	if b["u_care"].Spent != 0.2 || b["u_care"].Reserved != 0 || c.actuals["DATASET#tlcVERSION#000001the ingest"] != 0.2 {
		t.Fatalf("settled %+v %+v", b, c.actuals)
	}
}

func TestAFlexRunReservesAtTheFlexPrice(t *testing.T) {
	req := ingest
	req.Workers, req.TimeoutMinutes, req.ExecutionClass = 10, 120, "FLEX"
	if got := gate.Amount(req); got < 5.7999 || got > 5.8001 {
		t.Fatalf("10 Flex workers for 2 hours = %v, want 5.80", got)
	}
}

func TestACopyReservesItsEstimateAndTheStageLimitHoldsWithNoUnitLimit(t *testing.T) {
	g, _, _ := setUp(t, 1)
	copyStep := gate.Request{Unit: "u_care", Step: "the copy", USD: 1.5, TimeoutMinutes: 120}
	var refused *gate.BudgetRefused
	if _, err := g.Handle(context.Background(), copyStep); !errors.As(err, &refused) || refused.Unit != org.RootUnit || refused.Limit != 1 {
		t.Fatalf("Care has no limit on its path, so the stage limit of 1 USD holds: %v", err)
	}
	copyStep.USD = 0.5
	if got, err := g.Handle(context.Background(), copyStep); err != nil || got.USD != 0.5 {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestBadRequestsAndRelease(t *testing.T) {
	g, r, c := setUp(t, 20)
	ctx := context.Background()
	if _, err := g.Handle(ctx, gate.Request{Step: "x"}); !errors.Is(err, gate.ErrBadRequest) {
		t.Fatalf("no size: %v", err)
	}
	if _, err := g.Handle(ctx, gate.Request{Op: "drop"}); !errors.Is(err, gate.ErrBadRequest) {
		t.Fatalf("op: %v", err)
	}
	req := ingest
	req.Unit = "u_care"
	c.fail = errors.New("table down")
	if _, err := g.Handle(ctx, req); err == nil || len(r.Reservations) != 0 {
		t.Fatalf("a failed estimate write fails the gate and releases its reservation: %v %+v", err, r.Reservations)
	}
	if _, err := g.Handle(ctx, gate.Request{Op: gate.OpRelease, Reservation: "res1"}); err != nil {
		t.Fatal(err)
	}
	req.Unit = "u_fraud"
	var refused *gate.BudgetRefused
	if _, err := g.Handle(ctx, req); !errors.As(err, &refused) {
		t.Fatalf("a refusal stays a refusal when its record fails: %v", err)
	}
}

func TestARunOverItsOwnCapIsRefusedAndRecordedUnderItReserves(t *testing.T) {
	g, _, c := setUp(t, 100)
	first := gate.Request{Unit: "u_root", Step: "first model", WorkerType: "G.1X", Workers: 4, TimeoutMinutes: 20, CapUSD: 0.5,
		Record: &gate.Record{PK: "BRAIN#card_history", SK: "FIRST#label-card_history-is_fraud#2"}}
	_, err := g.Handle(context.Background(), first)
	var refused *gate.BudgetRefused
	if !errors.As(err, &refused) || refused.Limit != 0.5 || refused.Estimate < 0.58 || len(c.refusals) != 1 {
		t.Fatalf("4 workers for 20 minutes (0.59 USD) passed the 0.50 USD cap: %v %+v", err, c.refusals)
	}
	if !strings.Contains(refused.Message, "over the 0.50 USD cap") {
		t.Fatalf("message %q", refused.Message)
	}
	first.TimeoutMinutes = 15
	if got, err := g.Handle(context.Background(), first); err != nil || got.Reservation == "" || got.USD > 0.5 {
		t.Fatalf("a run under the cap was not reserved: %+v %v", got, err)
	}
}

func TestAGlueSettleTakesTheRunsMeasuredCostNotItsEstimate(t *testing.T) {
	g, r, c := setUp(t, 20)
	req := ingest
	req.Unit, req.Workers, req.TimeoutMinutes = "u_care", 4, 60
	if _, err := g.Handle(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	run := &gate.GlueRun{ExecutionTime: 180, MaxCapacity: 2, ExecutionClass: "STANDARD", Attempt: 1}
	got, err := g.Handle(context.Background(), gate.Request{Op: gate.OpSettle, Reservation: "res1", Cost: 1.76, Step: "the ingest", Record: req.Record, GlueRun: run})
	want := 360.0 / 3600 * org.USDPerDPUHour
	near := func(a float64) bool { return math.Abs(a-want) < 1e-9 }
	if err != nil || !near(got.USD) || c.last.DPUSeconds != 360 || !near(c.last.USD) || c.last.RunSeconds != 180 {
		t.Fatalf("3 minutes on 2 DPU settle at 360 DPU seconds and %v USD, got %+v %+v %v", want, got, c.last, err)
	}
	b, _ := r.ReadBudgets(context.Background(), []string{"u_care"}, org.KindGlue, "2026-12")
	if !near(b["u_care"].Spent) || b["u_care"].Reserved != 0 {
		t.Fatalf("spent %+v", b)
	}
	if s, _ := (gate.GlueRun{ExecutionTime: 5, MaxCapacity: 2}).Measured(); s != 120 {
		t.Fatalf("a run under a minute bills the minute: %v DPU seconds", s)
	}
	if s, usd := (gate.GlueRun{DPUSeconds: 900, ExecutionTime: 600, MaxCapacity: 10, ExecutionClass: "FLEX"}).Measured(); s != 900 || math.Abs(usd-900.0/3600*org.USDPerFlexHour) > 1e-9 {
		t.Fatalf("a run that reports DPU seconds is priced from them at its class rate: %v %v", s, usd)
	}
}

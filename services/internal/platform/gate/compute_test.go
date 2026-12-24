package gate_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

func computeGate(t *testing.T, compute float64) gate.Gate {
	t.Helper()
	g, _, _ := setUp(t, 100)
	g.Limits.StageComputeUSD = compute
	return g
}

var candidate = gate.Request{Unit: "u_fraud", Kind: org.KindSageMaker, Step: "recipe train candidate xgboost-sagemaker", USD: 0.46, TimeoutMinutes: 120}

func TestAStageWithNoComputeBudgetStartsNoSageMakerTask(t *testing.T) {
	g := computeGate(t, 0)
	for _, r := range []gate.Request{candidate, {Op: gate.OpPreflight, Step: "recipe train candidates", USD: 0.46}} {
		_, err := g.Handle(context.Background(), r)
		var refused *gate.BudgetRefused
		if !errors.As(err, &refused) || !strings.Contains(refused.Message, "limits.computeUsd") {
			t.Fatalf("op %q: want a refusal that names limits.computeUsd, got %v", r.Op, err)
		}
	}
}

func TestAPreflightOverThePlantedComputeBudgetIsRefusedBeforeAnyReservation(t *testing.T) {
	g := computeGate(t, 0.40)
	_, err := g.Handle(context.Background(), gate.Request{Op: gate.OpPreflight, Step: "recipe train candidates", USD: 0.46})
	var refused *gate.BudgetRefused
	if !errors.As(err, &refused) || refused.Limit != 0.40 || refused.Estimate != 0.46 {
		t.Fatalf("want the 0.40 USD compute budget to refuse 0.46 USD, got %v", err)
	}
	if _, err := g.Handle(context.Background(), gate.Request{Op: gate.OpPreflight, Step: "recipe train candidates", USD: 0.30}); err != nil {
		t.Fatalf("0.30 USD fits 0.40 USD: %v", err)
	}
}

func TestASageMakerTaskReservesAndSettlesUnderTheComputeBudgetAndGlueSpendCounts(t *testing.T) {
	g := computeGate(t, 0.60)
	ctx := context.Background()
	glue := gate.Request{Unit: "u_fraud", Step: "the ingest", USD: 0.25, TimeoutMinutes: 30}
	if _, err := g.Handle(ctx, glue); err != nil {
		t.Fatalf("a Glue start under its own limit: %v", err)
	}
	res, err := g.Handle(ctx, candidate)
	var refused *gate.BudgetRefused
	if !errors.As(err, &refused) {
		t.Fatalf("0.25 USD of Glue leaves 0.35 USD, so 0.46 USD must be refused; got %v %v", res, err)
	}
	small := candidate
	small.USD = 0.30
	res, err = g.Handle(ctx, small)
	if err != nil || res.Reservation == "" {
		t.Fatalf("0.30 USD fits: %v %v", res, err)
	}
	if _, err := g.Handle(ctx, gate.Request{Op: gate.OpSettle, Reservation: res.Reservation, Cost: 0.01}); err != nil {
		t.Fatalf("settle: %v", err)
	}
}

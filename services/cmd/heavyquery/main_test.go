package main

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type fakeBudget struct {
	calls  []gate.Request
	refuse error
}

func (f *fakeBudget) Handle(_ context.Context, r gate.Request) (gate.Response, error) {
	f.calls = append(f.calls, r)
	if r.Op == "" && f.refuse != nil {
		return gate.Response{}, f.refuse
	}
	return gate.Response{Reservation: "res1"}, nil
}

type fakeRunner struct {
	rows    []readout.Row
	scanned int64
	err     error
	ran     int
}

func (f *fakeRunner) RunMeasured(context.Context, string, []string) (rows []readout.Row, id string, scanned int64, err error) {
	f.ran++
	return f.rows, "q1", f.scanned, f.err
}

func TestAHeavyQueryHoldsItsEstimateThenSettlesWhatItScanned(t *testing.T) {
	b := &fakeBudget{}
	q := &fakeRunner{rows: make([]readout.Row, 150), scanned: 400 << 30}
	got, err := run(context.Background(), b, q, event{Unit: "u_care", SQL: "SELECT count(*) FROM t", Bytes: 200 << 30})
	if err != nil || len(got.Rows) != readout.MaxRows || got.QueryID != "q1" || got.EstimateUSD < 1.07 || got.ActualUSD < 2.14 {
		t.Fatalf("%+v %v", got, err)
	}
	if len(b.calls) != 2 || b.calls[0].USD != got.EstimateUSD || b.calls[0].Step != "query" || b.calls[1].Op != gate.OpSettle || b.calls[1].Cost != got.ActualUSD {
		t.Fatalf("calls %+v", b.calls)
	}
}

func TestAHeavyQueryOverItsLimitNeverStarts(t *testing.T) {
	b := &fakeBudget{refuse: &gate.BudgetRefused{Message: "over"}}
	q := &fakeRunner{}
	var refused *gate.BudgetRefused
	if _, err := run(context.Background(), b, q, event{Unit: "u_care", SQL: "SELECT 1", Bytes: 1}); !errors.As(err, &refused) || q.ran != 0 {
		t.Fatalf("%v ran %d", err, q.ran)
	}
	if _, err := run(context.Background(), b, q, event{SQL: ""}); !errors.Is(err, errNoSQL) {
		t.Fatalf("no sql: %v", err)
	}
	q.err = errors.New("cancelled")
	b.refuse = nil
	if _, err := run(context.Background(), b, q, event{SQL: "SELECT 1", Bytes: 1}); err == nil || len(b.calls) != 3 || b.calls[2].Op != gate.OpSettle {
		t.Fatalf("a failed query still settles: %v %+v", err, b.calls)
	}
}

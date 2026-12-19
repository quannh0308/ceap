package main

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
)

type ledgerLine struct {
	family     string
	dpuSeconds float64
	usd        float64
}

type fakeGlueLedger struct {
	lines []ledgerLine
	err   error
}

func (f *fakeGlueLedger) AddGlue(_ context.Context, family string, _ time.Time, dpuSeconds, usd float64) error {
	f.lines = append(f.lines, ledgerLine{family, dpuSeconds, usd})
	return f.err
}

func TestEveryEndedRunReachesTheLedgerBeforeTheReservationCheck(t *testing.T) {
	l, f, _ := limitedFixture(t, 1)
	ledger := &fakeGlueLedger{}
	l.ledger = ledger
	f.runs["ungated"] = map[string]string{"--dataset_id": "nyc_yellow"}
	f.runs["brain"] = map[string]string{"--cost_pk": "BRAIN#card_history"}
	f.runs["none"] = map[string]string{}
	for _, id := range []string{"ungated", "brain", "none"} {
		if err := l.Settle(context.Background(), "ceap-dev-cube", id); err != nil {
			t.Fatal(err)
		}
	}
	f.class = gluetypes.ExecutionClassFlex
	if err := l.Settle(context.Background(), "ceap-dev-cube", "ungated"); err != nil {
		t.Fatal(err)
	}
	want := []ledgerLine{{"nyc_yellow", 360, 0.044}, {"card_history", 360, 0.044}, {"_stage", 360, 0.044}, {"nyc_yellow", 360, 0.029}}
	if len(ledger.lines) != len(want) {
		t.Fatalf("lines %+v", ledger.lines)
	}
	for i, w := range want {
		if g := ledger.lines[i]; g.family != w.family || g.dpuSeconds != w.dpuSeconds || math.Abs(g.usd-w.usd) > 1e-9 {
			t.Fatalf("line %d %+v want %+v", i, g, w)
		}
	}
	ledger.err = errors.New("boom")
	if err := l.Settle(context.Background(), "ceap-dev-cube", "ungated"); err != nil {
		t.Fatalf("a ledger failure must not fail the settle: %v", err)
	}
}

func TestARunWithoutDPUSecondsIsBilledAtLeastAMinute(t *testing.T) {
	s, usd := ledgerCost(&gluetypes.JobRun{ExecutionTime: 12, MaxCapacity: ptr(2.0)})
	if s != 120 || math.Abs(usd-120.0/3600*0.44) > 1e-12 {
		t.Fatalf("%v %v", s, usd)
	}
}

func ptr[T any](v T) *T { return &v }

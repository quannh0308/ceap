package readout

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

var fraudCheck = program.Spec{Program: "fraud-check", Success: MetricLoss, Holdout: 0.05, Actions: []program.Action{{Kind: "hold"}}}

func fraudRunner() *fakeRunner {
	return &fakeRunner{answers: map[string][]Row{
		"bool_or":                      {{"treated", "19000", "40", "false"}, {"holdout", "1000", "0", "false"}},
		"amount ELSE":                  {{"treated", "19000", "380000.5", "57"}, {"holdout", "1000", "90000", "0"}},
		"FROM results":                 {{"confirm", "30"}, {"deny", "8"}, {"timeout", "2"}, {"other", "9"}},
		"count(DISTINCT subject) FROM": {{"treated", "19000"}, {"holdout", "1000"}},
	}}
}

func TestBuildReadoutReportsLossFrictionAndHolds(t *testing.T) {
	r, err := BuildReadout(context.Background(), fraudRunner(), fraudCheck, window, Extras{})
	if err != nil {
		t.Fatal(err)
	}
	want := &Fraud{
		Treated:  LossStats{Payments: 19000, LossPer1000: 20000.026, FrictionPer1000: 3},
		Holdout:  LossStats{Payments: 1000, LossPer1000: 90000},
		Released: 30, Kept: 8, TimedOut: 2,
	}
	if diff := cmp.Diff(want, r.Fraud); diff != "" {
		t.Fatalf("fraud (-want +got):\n%s", diff)
	}
}

func TestBuildReadoutWithoutTheLossMetricHasNoFraud(t *testing.T) {
	r, err := BuildReadout(context.Background(), reviewRunner(), reviewRequest, window, Extras{})
	if err != nil || r.Fraud != nil {
		t.Fatalf("fraud %+v, err %v", r.Fraud, err)
	}
}

func TestReadFraudRejectsBadRows(t *testing.T) {
	cases := map[string]map[string][]Row{
		"loss width":  {"amount ELSE": {{"treated", "1"}}},
		"loss amount": {"amount ELSE": {{"treated", "1", "x", "0"}}},
		"loss count":  {"amount ELSE": {{"treated", "x", "1", "0"}}},
		"holds width": {"FROM results": {{"confirm"}}},
		"holds count": {"FROM results": {{"confirm", "x"}}},
	}
	for name, answers := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := readFraud(context.Background(), &fakeRunner{answers: answers}, []string{"p", "a", "b"}, ""); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	if _, err := readFraud(context.Background(), &fakeRunner{err: errors.New("boom")}, []string{"p", "a", "b"}, ""); err == nil {
		t.Fatal("a failed query must fail")
	}
}

func TestScalePer1000OfNoPayments(t *testing.T) {
	if scalePer1000(5, 0) != 0 {
		t.Fatal("no payments must give 0")
	}
}

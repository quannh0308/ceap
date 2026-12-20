package readout

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

var dataFix = program.Spec{Program: "data-fix", Success: MetricTimeToFix, Holdout: 0.05, Actions: []program.Action{{Kind: "fix"}, {Kind: "route"}}}

func hours(v float64) *float64 { return &v }

func fixRunner() *fakeRunner {
	return &fakeRunner{answers: map[string][]Row{
		"bool_or":                      {{"treated", "40", "30", "false"}, {"holdout", "35", "10", "false"}},
		"approx_percentile":            {{"treated", "30", "5.25", "20.5"}, {"holdout", "10", "48", ""}},
		"coalesce(closed_by":           {{"fix", "22"}, {"route", "8"}, {"none", "10"}, {"open", "35"}, {"organic", "1"}},
		"count(DISTINCT subject) FROM": {{"treated", "40"}, {"holdout", "35"}},
	}}
}

func TestBuildReadoutReportsTimeToFixAndClosedBy(t *testing.T) {
	r, err := BuildReadout(context.Background(), fixRunner(), dataFix, window, Extras{})
	if err != nil {
		t.Fatal(err)
	}
	want := &TimeToFix{
		Treated: FixTime{Closed: 30, MedianHours: hours(5.25), P90Hours: hours(20.5)},
		Holdout: FixTime{Closed: 10, MedianHours: hours(48)},
		ByFix:   22, ByRoute: 8, ByNone: 10, Open: 35,
	}
	if diff := cmp.Diff(want, r.TimeToFix); diff != "" {
		t.Fatalf("time to fix (-want +got):\n%s", diff)
	}
}

func TestBuildReadoutWithoutTimeToFixHasNoSection(t *testing.T) {
	r, err := BuildReadout(context.Background(), reviewRunner(), reviewRequest, window, Extras{})
	if err != nil || r.TimeToFix != nil {
		t.Fatalf("time to fix %+v, err %v", r.TimeToFix, err)
	}
}

func TestReadTimeToFixRejectsBadRows(t *testing.T) {
	cases := map[string]map[string][]Row{
		"time width":    {"approx_percentile": {{"treated", "1"}}},
		"time count":    {"approx_percentile": {{"treated", "x", "1", "2"}}},
		"median":        {"approx_percentile": {{"treated", "1", "x", "2"}}},
		"p90":           {"approx_percentile": {{"treated", "1", "1", "x"}}},
		"closed width":  {"coalesce(closed_by": {{"fix"}}},
		"closed counts": {"coalesce(closed_by": {{"fix", "x"}}},
	}
	for name, answers := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := readTimeToFix(context.Background(), &fakeRunner{answers: answers}, []string{"p", "a", "b"}, ""); err == nil {
				t.Fatal("want an error")
			}
		})
	}
	boom := errors.New("boom")
	if _, err := readTimeToFix(context.Background(), &fakeRunner{err: boom}, []string{"p", "a", "b"}, ""); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	closedOnly := &fakeRunner{answers: map[string][]Row{"coalesce(closed_by": {{"fix", "x"}}}}
	if err := countClosedBy(context.Background(), &fakeRunner{err: boom}, nil, "", &TimeToFix{}); !errors.Is(err, boom) {
		t.Fatalf("closed err %v", err)
	}
	if err := countClosedBy(context.Background(), closedOnly, nil, "", &TimeToFix{}); err == nil {
		t.Fatal("want a bad row")
	}
}

package readout

import (
	"context"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

func valueSpec() program.Spec {
	s := winBack
	s.Outcome = &program.Outcome{SQL: "SELECT 1", WindowDays: 30}
	return s
}

func TestReadoutGivesTheAverageValueDifferenceWithItsInterval(t *testing.T) {
	q := &fakeRunner{answers: map[string][]Row{"var_samp": {{"treated", "400", "400", "12.5", "100"}, {"holdout", "100", "100", "10", "100"}}}}
	r, err := BuildReadout(context.Background(), q, valueSpec(), window, Extras{})
	if err != nil {
		t.Fatal(err)
	}
	want := &Value{Treated: ValueArm{Subjects: 400, Mean: 12.5, variance: 100}, Holdout: ValueArm{Subjects: 100, Mean: 10, variance: 100}, Diff: 2.5, CI95: [2]float64{0.309, 4.691}, WindowDays: 30}
	if diff := cmp.Diff(want, r.Value, cmp.AllowUnexported(ValueArm{})); diff != "" {
		t.Fatal(diff)
	}
}

func TestReadoutHasNoValueWithoutAmountsOrSubjects(t *testing.T) {
	cases := map[string][]Row{
		"no amounts":   {{"treated", "400", "0", "0", "0"}, {"holdout", "100", "0", "0", "0"}},
		"one control":  {{"treated", "400", "400", "1", "1"}, {"holdout", "1", "1", "1", "0"}},
		"only treated": {{"treated", "400", "400", "1", "1"}},
	}
	for name, rows := range cases {
		q := &fakeRunner{answers: map[string][]Row{"var_samp": rows}}
		r, err := BuildReadout(context.Background(), q, valueSpec(), window, Extras{})
		if err != nil || r.Value != nil {
			t.Fatalf("%s: value %+v err %v", name, r.Value, err)
		}
	}
	if r, err := BuildReadout(context.Background(), reviewRunner(), reviewRequest, window, Extras{}); err != nil || r.Value != nil {
		t.Fatalf("answered program: value %+v err %v", r.Value, err)
	}
}

func TestReadoutRejectsABadValueRow(t *testing.T) {
	for _, row := range []Row{{"treated", "1"}, {"treated", "x", "1", "1", "1"}, {"treated", "1", "1", "x", "1"}} {
		q := &fakeRunner{answers: map[string][]Row{"var_samp": {row}}}
		if _, err := BuildReadout(context.Background(), q, valueSpec(), window, Extras{}); err == nil {
			t.Fatalf("row %v: want an error", row)
		}
	}
}

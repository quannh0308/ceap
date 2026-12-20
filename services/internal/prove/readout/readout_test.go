package readout

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

type fakeRunner struct {
	answers map[string][]Row
	err     error
	calls   []string
	params  [][]string
}

func (f *fakeRunner) RunQuery(_ context.Context, sql string, params []string) ([]Row, error) {
	f.calls, f.params = append(f.calls, sql), append(f.params, params)
	for prefix, rows := range f.answers {
		if strings.Contains(sql, prefix) {
			return rows, f.err
		}
	}
	return nil, f.err
}

var reviewRequest = program.Spec{
	Program: "review-request", Success: "answered", Holdout: 0.1,
	Actions:     []program.Action{{Kind: "ask"}},
	Arbitration: program.Arbitration{Budget: map[string]float64{"asks_per_person_per_day": 1}},
}

var catalogFill = program.Spec{Program: "catalog-fill", Success: "description_present_and_correct", Holdout: 0.1, Actions: []program.Action{{Kind: "auto_fill"}, {Kind: "ask"}}}

var window = Window{From: "2026-11-11", To: "2026-12-08"}

func reviewRunner() *fakeRunner {
	return &fakeRunner{answers: map[string][]Row{
		"bool_or":                      {{"treated", "1820", "528", "true"}, {"holdout", "201", "7", "true"}},
		"SELECT kind":                  {{"ask", "1640", "528"}},
		"count(DISTINCT subject) FROM": {{"treated", "1820"}, {"holdout", "201"}},
		"FROM actions":                 {{"1640", "180"}},
	}}
}

func TestBuildReadoutReportsArmsUpliftKindsAndBudget(t *testing.T) {
	auc := 0.68
	r, err := BuildReadout(context.Background(), reviewRunner(), reviewRequest, window, Extras{OrganicFactor: 0.1, ReplayAUC: &auc})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusOK || r.Uplift == nil || r.Uplift.Abs != 0.255 || r.Uplift.CI95 != [2]float64{0.222, 0.288} {
		t.Fatalf("readout %+v uplift %+v", r, r.Uplift)
	}
	if diff := cmp.Diff(ArmStats{Outcomes: 201, Successes: 7, Rate: 0.035}, r.Arms["holdout"]); diff != "" {
		t.Fatalf("holdout (-want +got):\n%s", diff)
	}
	if k := r.Kinds[0]; k.Kind != "ask" || *k.AnswersPer1000 != 322 || k.SuccessRate != 0.322 {
		t.Fatalf("kinds %+v", r.Kinds)
	}
	want := []BudgetUse{{Key: "asks_per_person_per_day", Used: 1640, Deferred: 180}}
	if diff := cmp.Diff(want, r.Budget); diff != "" || r.HoldoutShare != (HoldoutShare{0.1, 0.099}) {
		t.Fatalf("budget (-want +got):\n%s share %+v", diff, r.HoldoutShare)
	}
	if !r.Replayed || *r.ReplayAUC != 0.68 || *r.OrganicFactor != 0.1 || r.Autofill != nil || len(r.Warnings) != 0 {
		t.Fatalf("readout %+v", r)
	}
}

func TestBuildReadoutWithASmallArmHasNoUplift(t *testing.T) {
	q := reviewRunner()
	q.answers["bool_or"] = []Row{{"treated", "300", "90", "false"}, {"holdout", "29", "1", "false"}}
	r, err := BuildReadout(context.Background(), q, reviewRequest, window, Extras{})
	if err != nil || r.Status != StatusInsufficient || r.Uplift != nil || r.Replayed || r.ReplayAUC != nil {
		t.Fatalf("readout %+v, err %v", r, err)
	}
}

func TestBuildReadoutShowsTheMaskedAccuracyOfCatalogFill(t *testing.T) {
	q := &fakeRunner{answers: map[string][]Row{
		"bool_or":     {{"treated", "500", "450", "false"}, {"holdout", "50", "5", "false"}},
		"SELECT kind": {{"auto_fill", "400", "400"}, {"ask", "100", "50"}},
	}}
	masked := []chooser.MaskedCheck{{Field: "description", Filled: 400, Correct: 376}}
	r, err := BuildReadout(context.Background(), q, catalogFill, window, Extras{Masked: masked})
	if err != nil {
		t.Fatal(err)
	}
	want := &Autofill{MaskedAccuracy: 0.94, Checked: 400, ExpectedCorrectRate: 0.852}
	if diff := cmp.Diff(want, r.Autofill); diff != "" || len(r.Budget) != 0 {
		t.Fatalf("autofill (-want +got):\n%s", diff)
	}
}

func TestBuildReadoutFiltersByVersion(t *testing.T) {
	q := reviewRunner()
	if _, err := BuildReadout(context.Background(), q, reviewRequest, Window{From: "2026-11-11", To: "2026-12-08", Version: 3}, Extras{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(q.calls[0], "program_version = ?") || q.params[0][3] != "3" || strings.Contains(q.calls[3], "program_version") {
		t.Fatalf("calls %v params %v", q.calls, q.params)
	}
}

func TestBuildReadoutErrors(t *testing.T) {
	bad := reviewRunner()
	bad.answers["bool_or"] = []Row{{"treated", "x", "1", "true"}}
	short := reviewRunner()
	short.answers["SELECT kind"] = []Row{{"ask"}}
	cases := []struct {
		name string
		q    *fakeRunner
		spec program.Spec
		want error
	}{
		{"bad program", reviewRunner(), program.Spec{Program: "X"}, ErrInvalidWindow},
		{"query fails", &fakeRunner{err: ErrPending}, reviewRequest, ErrPending},
		{"bad number", bad, reviewRequest, ErrBadRow},
		{"short row", short, reviewRequest, ErrBadRow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildReadout(context.Background(), tc.q, tc.spec, window, Extras{}); !errors.Is(err, tc.want) {
				t.Fatalf("err %v, want %v", err, tc.want)
			}
		})
	}
}

func TestResolveWindow(t *testing.T) {
	today := time.Date(2026, 12, 9, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		name, from, to string
		want           Window
		err            error
	}{
		{"default 28 days", "", "", Window{From: "2026-11-11", To: "2026-12-09"}, nil},
		{"given", "2026-01-01", "2026-02-01", Window{From: "2026-01-01", To: "2026-02-01"}, nil},
		{"from after to", "2026-03-01", "2026-02-01", Window{}, ErrInvalidWindow},
		{"too long", "2024-01-01", "2026-02-01", Window{}, ErrInvalidWindow},
		{"bad from", "x", "", Window{}, ErrInvalidWindow},
		{"bad to", "", "x", Window{}, ErrInvalidWindow},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ResolveWindow(tc.from, tc.to, 0, today)
			if !errors.Is(err, tc.err) || got != tc.want {
				t.Fatalf("got %+v, err %v", got, err)
			}
		})
	}
}

func TestComputeUplift(t *testing.T) {
	cases := []struct {
		name string
		t, h ArmStats
		ok   bool
		abs  float64
	}{
		{"zero rates", ArmStats{Outcomes: 50}, ArmStats{Outcomes: 50}, true, 0},
		{"equal arms", ArmStats{Outcomes: 100, Rate: 0.3}, ArmStats{Outcomes: 100, Rate: 0.3}, true, 0},
		{"small holdout", ArmStats{Outcomes: 100, Rate: 0.3}, ArmStats{Outcomes: 29, Rate: 0.1}, false, 0},
		{"small treated", ArmStats{Outcomes: 29, Rate: 0.3}, ArmStats{Outcomes: 100, Rate: 0.1}, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := computeUplift(tc.t, tc.h)
			if ok != tc.ok || got.Abs != tc.abs {
				t.Fatalf("uplift %+v, ok %v", got, ok)
			}
		})
	}
}

func TestUpliftOnlyWithEnoughOutcomesAndInsideItsInterval(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		arm := func(label string) ArmStats {
			n := rapid.IntRange(0, 5000).Draw(t, label+"n")
			k := rapid.IntRange(0, n).Draw(t, label+"k")
			return ArmStats{Outcomes: n, Successes: k, Rate: rate(k, n)}
		}
		tr, ho := arm("t"), arm("h")
		uplift, ok := computeUplift(tr, ho)
		if ok != (tr.Outcomes >= MinArmOutcomes && ho.Outcomes >= MinArmOutcomes) {
			t.Fatalf("ok %v for %+v %+v", ok, tr, ho)
		}
		if ok && (uplift.CI95[0] > uplift.Abs || uplift.CI95[1] < uplift.Abs) {
			t.Fatalf("uplift %+v", uplift)
		}
	})
}

func TestCheckHoldoutShare(t *testing.T) {
	cases := []struct {
		name             string
		treated, holdout int
		want             []string
	}{
		{"on target", 90_000, 10_000, nil},
		{"drifted", 88_000, 12_000, []string{WarnHoldoutDrift}},
		{"too few subjects", 880, 120, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := checkHoldoutShare(0.1, tc.treated, tc.holdout); !cmp.Equal(got, tc.want) {
				t.Fatalf("got %v", got)
			}
		})
	}
}

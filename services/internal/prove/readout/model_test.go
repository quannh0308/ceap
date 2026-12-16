package readout

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

func rankedSpec(budget int) program.Spec {
	s := reviewRequest
	s.Rank = &program.Rank{Model: "response-propensity", BudgetPerDay: budget}
	return s
}

func TestCompareOrdersAtTheSameBudget(t *testing.T) {
	rows := []scoredOutcome{{"a", 0.1, false}, {"b", 0.9, true}, {"c", 0.8, true}, {"d", -1, false}}
	cases := []struct {
		name            string
		k               int
		wantModel, want float64
	}{
		{"k2", 2, 1, 0.5},
		{"k4", 4, 0.5, 0.5},
		{"k0", 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			model, rule := compareOrders(rows, tc.k)
			if model != tc.wantModel || rule != tc.want {
				t.Fatalf("model %v rule %v", model, rule)
			}
		})
	}
}

func TestBuildReadoutAddsTheModelSection(t *testing.T) {
	q := reviewRunner()
	q.answers["JOIN gaps"] = []Row{{"a", "0.2", "true"}, {"b", "0.9", "true"}, {"c", "", "false"}, {"d", "0.8", "false"}}
	auc := 0.78
	x := Extras{Champion: &Champion{Version: 3, OfflineGainAtBudget: 0.148}, ReplayAUC: &auc, OrganicFactor: 0.1}
	r, err := BuildReadout(context.Background(), q, rankedSpec(2), window, x)
	if err != nil {
		t.Fatal(err)
	}
	m := r.Model
	if m == nil || m.Version != 3 || m.K != 2 || m.ModelValue != 0.5 || m.RuleValue != 1 || *m.HoldoutGainAtBudget != -0.5 || !m.Replayed || *m.ReplayAUC != 0.78 {
		t.Fatalf("model %+v", m)
	}
}

func TestBuildReadoutWithoutAChampionHasNoModelSection(t *testing.T) {
	r, err := BuildReadout(context.Background(), reviewRunner(), rankedSpec(0), window, Extras{})
	if err != nil || r.Model != nil {
		t.Fatalf("model %+v err %v", r.Model, err)
	}
}

func TestReadModelDefaultsTheBudgetAndRejectsBadRows(t *testing.T) {
	q := &fakeRunner{answers: map[string][]Row{"JOIN gaps": {{"a", "", "false"}}}}
	m, err := readModel(context.Background(), q, nil, rankedSpec(0), Champion{Version: 1}, nil)
	if err != nil || m.K != DefaultAskBudget || m.HoldoutGainAtBudget != nil || m.Replayed {
		t.Fatalf("model %+v err %v", m, err)
	}
	q.answers["JOIN gaps"] = []Row{{"a", "x", "true"}}
	if _, err := readModel(context.Background(), q, nil, rankedSpec(2), Champion{}, nil); !errors.Is(err, ErrBadRow) {
		t.Fatalf("err = %v", err)
	}
	q.answers["JOIN gaps"] = []Row{{"a"}}
	if _, err := readModel(context.Background(), q, nil, rankedSpec(2), Champion{}, nil); err == nil {
		t.Fatal("want an error")
	}
	q.err = errors.New("boom")
	if _, err := readModel(context.Background(), q, nil, rankedSpec(2), Champion{}, nil); err == nil {
		t.Fatal("want an error")
	}
}

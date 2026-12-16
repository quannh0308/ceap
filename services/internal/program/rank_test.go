package program

import (
	"context"
	"errors"
	"testing"
	"testing/fstest"

	"github.com/google/go-cmp/cmp"
)

type fakeOwners map[string]string

func (f fakeOwners) OwnerOfModel(_ context.Context, model string) (string, error) {
	if model == "broken" {
		return "", errors.New("store down")
	}
	return f[model], nil
}

func TestValidateRank(t *testing.T) {
	dir := fstest.MapFS{
		"features.sql": {Data: []byte("SELECT a FROM {{dataset}}")},
		"two.sql":      {Data: []byte("SELECT 1; SELECT 2")},
	}
	owners := fakeOwners{"taken": "catalog-fill", "mine": "review-request"}
	cases := []struct {
		name    string
		rank    *Rank
		want    []Problem
		wantErr error
	}{
		{"no rank", nil, nil, nil},
		{"valid", &Rank{Model: "mine", Features: "features.sql"}, nil, nil},
		{"missing file", &Rank{Model: "m", Features: "nope.sql"}, []Problem{{"rank.features", "names nope.sql, which is not in the program folder"}}, nil},
		{"bad name", &Rank{Model: "m", Features: "../x"}, []Problem{{"rank.features", "must name a .sql file that matches " + GapsFileRule}}, nil},
		{"two statements", &Rank{Model: "m", Features: "two.sql"}, []Problem{{"rank.features", "must be one SELECT statement"}}, nil},
		{"negative", &Rank{Model: "m", MinGainAtBudget: -1}, []Problem{{"rank", "min_gain_at_budget and budget_per_day must be 0 or more"}}, nil},
		{"owned", &Rank{Model: "taken"}, nil, ErrModelOwned},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ValidateRank(context.Background(), Spec{Program: "review-request", Rank: tc.rank}, dir, owners)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestValidateRankWrapsStoreErrors(t *testing.T) {
	_, err := ValidateRank(context.Background(), Spec{Rank: &Rank{Model: "broken"}}, fstest.MapFS{}, fakeOwners{})
	if err == nil || errors.Is(err, ErrModelOwned) {
		t.Fatalf("err = %v", err)
	}
}

func TestEffectiveMinGainAtBudgetDefaultsTo2Percent(t *testing.T) {
	if got := (Rank{}).EffectiveMinGainAtBudget(); got != DefaultMinGainAtBudget {
		t.Fatalf("got %v", got)
	}
	if got := (Rank{MinGainAtBudget: 0.1}).EffectiveMinGainAtBudget(); got != 0.1 {
		t.Fatalf("got %v", got)
	}
}

package autofill

import (
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

func TestNormalizeValue(t *testing.T) {
	cases := []struct{ in, want string }{
		{"ZINC LACE BOX", "zinc lace box"},
		{"  Zinc\tLace \n Box  ", "zinc lace box"},
		{"", ""},
		{"   ", ""},
		{"Ärger  Öl", "ärger öl"},
	}
	for _, c := range cases {
		if got := NormalizeValue(c.in); got != c.want {
			t.Errorf("NormalizeValue(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestScoreCandidate(t *testing.T) {
	cases := []struct {
		name string
		c    Candidate
		want float64
	}{
		{"twelve that agree", Candidate{TopCount: 12, Total: 12}, 0.9231},
		{"one row", Candidate{TopCount: 1, Total: 1}, 0.5},
		{"split", Candidate{TopCount: 3, Total: 5}, 0.5},
		{"empty", Candidate{}, 0},
		{"huge never reaches one", Candidate{TopCount: 1_000_000, Total: 1_000_000}, MaxScore},
	}
	for _, c := range cases {
		if got := ScoreCandidate(c.c); got != c.want {
			t.Errorf("%s: ScoreCandidate = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestPickTop(t *testing.T) {
	cases := []struct {
		name   string
		counts []ValueCount
		want   Candidate
	}{
		{"clear winner", []ValueCount{{"a", "A", 2}, {"b", "B", 5}}, Candidate{Subject: "s", TopValue: "B", TopNorm: "b", TopCount: 5, Total: 7}},
		{"tie picks the first in sort order", []ValueCount{{"red", "Red", 3}, {"blue", "BLUE", 3}}, Candidate{Subject: "s", TopValue: "BLUE", TopNorm: "blue", TopCount: 3, Total: 6}},
		{"empty input", nil, Candidate{Subject: "s"}},
		{"zero counts are ignored", []ValueCount{{"a", "A", 0}}, Candidate{Subject: "s"}},
	}
	for _, c := range cases {
		if diff := cmp.Diff(c.want, PickTop("s", c.counts)); diff != "" {
			t.Errorf("%s (-want +got):\n%s", c.name, diff)
		}
	}
}

func genCounts(t *rapid.T) []ValueCount {
	norms := rapid.SliceOfDistinct(rapid.StringMatching(`[a-c]{1,3}`), func(s string) string { return s }).Draw(t, "norms")
	out := make([]ValueCount, len(norms))
	for i, n := range norms {
		out[i] = ValueCount{Norm: n, Raw: n, Count: rapid.IntRange(0, 50_000).Draw(t, "count")}
	}
	return out
}

func TestPropertyScoreIsBoundedAndStable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		counts := genCounts(t)
		c := PickTop("s", counts)
		score := ScoreCandidate(c)
		if score < 0 || score >= 1 {
			t.Fatalf("score %v is outside [0, 1)", score)
		}
		reversed := slices.Clone(counts)
		slices.Reverse(reversed)
		again := PickTop("s", reversed)
		if again != c || ScoreCandidate(again) != score {
			t.Fatalf("the pick depends on input order: %+v vs %+v", c, again)
		}
	})
}

func TestPropertyNormalizeIsIdempotent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := rapid.String().Draw(t, "s")
		once := NormalizeValue(s)
		if NormalizeValue(once) != once {
			t.Fatalf("NormalizeValue is not idempotent on %q", s)
		}
	})
}

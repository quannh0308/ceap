package chooser

import (
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

func ptr(v float64) *float64 { return &v }

func TestSuccessChance(t *testing.T) {
	expected := 0.3
	ask := program.Action{Kind: "ask", ExpectedResponse: &expected}
	fill := program.Action{Kind: "auto_fill"}
	cases := []struct {
		name      string
		gap       Gap
		action    program.Action
		estimated bool
		want      float64
	}{
		{"rule", Gap{}, ask, false, 0.3},
		{"model score", Gap{Score: ptr(0.8)}, ask, false, 0.8},
		{"estimate", Gap{}, fill, true, 0.6},
		{"score only for asks", Gap{Score: ptr(0.8)}, fill, true, 0.6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := successChance(tc.gap, tc.action, Estimate{Confidence: 0.6}, tc.estimated); got != tc.want {
				t.Fatalf("got %v want %v", got, tc.want)
			}
			p, ev := expectedValue(tc.gap, tc.action, Estimate{Confidence: 0.6}, tc.estimated)
			if p != tc.want || ev != p*valueOfSuccess-program.CostOf(tc.action) {
				t.Fatalf("p %v ev %v", p, ev)
			}
		})
	}
}

func TestRankGapsOrdersByScore(t *testing.T) {
	gaps := []Gap{
		{GapID: "a", Eligible: true, Score: ptr(0.2)},
		{GapID: "b", Eligible: false, Score: ptr(0.9)},
		{GapID: "c", Eligible: true, Score: ptr(0.7)},
		{GapID: "d", Eligible: true},
	}
	var ids []string
	for _, g := range rankGaps(gaps) {
		ids = append(ids, g.GapID)
	}
	if got := ids; len(got) != 3 || got[0] != "c" || got[1] != "a" || got[2] != "d" {
		t.Fatalf("order = %v", got)
	}
}

func TestRuleOrderIsKeptWithoutAChampion(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 30).Draw(t, "n")
		gaps := make([]Gap, n)
		var want []string
		for i := range gaps {
			gaps[i] = Gap{GapID: rapid.StringMatching(`[a-f0-9]{4}`).Draw(t, "id"), Eligible: rapid.Bool().Draw(t, "eligible")}
			if gaps[i].Eligible {
				want = append(want, gaps[i].GapID)
			}
		}
		got := rankGaps(gaps)
		if len(got) != len(want) {
			t.Fatalf("got %d gaps want %d", len(got), len(want))
		}
		for i := range got {
			if got[i].GapID != want[i] {
				t.Fatalf("position %d: %s want %s", i, got[i].GapID, want[i])
			}
		}
	})
}

func TestParseGapRowReadsTheScore(t *testing.T) {
	g, err := parseGapRow([]string{"g", "s", "f", "", "true", "0.25"})
	if err != nil || g.Score == nil || *g.Score != 0.25 {
		t.Fatalf("gap %+v err %v", g, err)
	}
	if g, _ := parseGapRow([]string{"g", "s", "f", "", "true", ""}); g.Score != nil {
		t.Fatalf("gap %+v", g)
	}
	if _, err := parseGapRow([]string{"g", "s", "f", "", "true", "x"}); err == nil {
		t.Fatal("want an error")
	}
	if _, err := parseGapRow([]string{"g"}); err == nil {
		t.Fatal("want an error")
	}
}

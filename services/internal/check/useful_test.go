package check

import (
	"testing"

	"pgregory.net/rapid"
)

var retailBounds = map[string]Bounds{"quantity": {Min: -80995, Max: 80995}, "price": {Min: 0, Max: 38970}}

func TestIsPlainRange(t *testing.T) {
	tests := []struct {
		rule string
		want bool
	}{
		{"quantity >= -80995 AND quantity <= 80995", true},
		{"quantity BETWEEN -80995 AND 80995", true},
		{"quantity >= - 90000", true},
		{"price >= 0", true},
		{"price > 0", false},
		{"quantity > 0", false},
		{"quantity < 0 AND invoice LIKE 'C%'", false},
		{"quantity >= -80995 OR quantity <= 0", false},
		{"country <> 'X'", false},
		{"abs(quantity) < 100000", false},
		{"0 <= price", false},
		{"quantity >=", false},
	}
	for _, tt := range tests {
		if got := IsPlainRange(tt.rule, retailBounds); got != tt.want {
			t.Errorf("%s: got %v", tt.rule, got)
		}
	}
}

func TestFilterUsefulDropsRulesThatTellNothing(t *testing.T) {
	cands := []Check{
		{ID: "range", Rule: "quantity >= -80995 AND quantity <= 80995"},
		{ID: "all", Rule: "country <> ''"},
		{ID: "none", Rule: "price < 0"},
		{ID: "failed", Rule: "length(stock_code) > 3"},
		{ID: "cancel", Rule: "quantity < 0 AND invoice LIKE 'C%'"},
		{ID: "short", Rule: "price > 1000"},
	}
	kept, dropped := FilterUseful(cands, []int64{9000, 1000, 0, -1, 19494}, 1000, retailBounds)
	if len(kept) != 1 || kept[0].ID != "cancel" || *kept[0].Matches != 19494 || kept[0].Rows != 1000 {
		t.Fatalf("kept %+v", kept)
	}
	if len(dropped) != 5 {
		t.Fatalf("dropped %v", dropped)
	}
}

func TestFilterUsefulKeepsOnlyRulesBetweenNoneAndAll(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		rows := rapid.Int64Range(1, 1000).Draw(t, "rows")
		n := rapid.IntRange(0, 6).Draw(t, "n")
		cands := make([]Check, n)
		matches := make([]int64, n)
		for i := range cands {
			cands[i] = Check{Rule: "price > 1"}
			matches[i] = rapid.Int64Range(-1, rows).Draw(t, "m")
		}
		kept, dropped := FilterUseful(cands, matches, rows, retailBounds)
		if len(kept)+len(dropped) != n {
			t.Fatalf("lost a candidate")
		}
		for _, k := range kept {
			if *k.Matches <= 0 || *k.Matches >= rows {
				t.Fatalf("kept %d of %d", *k.Matches, rows)
			}
		}
	})
}

func TestReviewCheckEditReplacesTheExplanation(t *testing.T) {
	m := int64(3)
	c := Check{Rule: "price > 0", Explain: "old", Matches: &m}
	got, err := ReviewCheck(c, "edit", Edit{Rule: "price > 1", Explain: "  Prices above one are normal.  "}, retailColumns)
	if err != nil || got.Explain != "Prices above one are normal." || got.Matches != nil {
		t.Fatalf("got %+v %v", got, err)
	}
	got, _ = ReviewCheck(c, "edit", Edit{Rule: "price > 1"}, retailColumns)
	if got.Explain != "old" {
		t.Fatalf("explain = %q", got.Explain)
	}
}

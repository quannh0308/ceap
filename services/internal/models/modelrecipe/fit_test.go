package modelrecipe

import (
	"strings"
	"testing"
)

func fitWords(r Recipe, f Facts) string {
	return strings.Join(FitWords(Fit(r, f)), " ")
}

func TestFitRefusesARecipeThatCanNeverPickOrLearn(t *testing.T) {
	base := Recipe{Title: "Members who left the club", Purpose: PurposeClassify, Unit: Unit{Kind: UnitSubscriber}, Blocks: map[string]Block{}}
	facts := Facts{Columns: map[string][]string{"club": {"member_id", "left_club", "tier"}}}
	noRule := setBlock(base, BlockSelect, `{}`)
	if got := fitWords(noRule, facts); !strings.Contains(got, "names no rule") {
		t.Errorf("no select rule: %q", got)
	}
	none := setBlock(setBlock(base, BlockSelect, `{"rule":"top_n","n":5}`), BlockTarget, `{"label":"column","condition":"left_club = 'yes'"}`)
	none = setBlock(none, BlockData, `{"population":"left_club = 'no' and tier = 'gold'"}`)
	if got := fitWords(none, facts); !strings.Contains(got, "no example of its outcome") {
		t.Errorf("filter removes every positive: %q", got)
	}
	bar := setBlock(base, BlockSelect, `{"rule":"score_at_least","threshold":1.5}`)
	if got := fitWords(bar, facts); !strings.Contains(got, "can never pick") {
		t.Errorf("bar no score meets: %q", got)
	}
	open := setBlock(base, BlockSelect, `{"rule":"score_at_most"}`)
	if got := fitWords(open, facts); !strings.Contains(got, "names no bar") {
		t.Errorf("no bar: %q", got)
	}
	good := setBlock(setBlock(base, BlockSelect, `{"rule":"top_n","n":5}`), BlockTarget, `{"label":"column","condition":"left_club = 'yes'"}`)
	if got := fitWords(good, Facts{Columns: facts.Columns}); got != "" {
		t.Errorf("a recipe that fits: %q", got)
	}
}

func TestFitNamesTitleWordsTheRecipeDoesNotUse(t *testing.T) {
	r := setBlock(Recipe{Title: "Gadgets likely to open the portal next week", Purpose: PurposeClassify, Unit: Unit{Kind: UnitCustomer}, Blocks: map[string]Block{}},
		BlockTarget, `{"label":"repurchase","horizonDays":7}`)
	r = setBlock(r, BlockSelect, `{"rule":"top_n","n":5}`)
	got := fitWords(r, Facts{Columns: map[string][]string{"sales": {"client_id", "sku", "amount"}}})
	if !strings.Contains(got, "gadgets, open and portal") || !strings.Contains(got, "order again within 7 days") {
		t.Errorf("outcome words: %q", got)
	}
	z := setBlock(Recipe{Title: "Warn Harbourside riders of slow Tuesday mornings", Purpose: PurposeForecast, Unit: Unit{Kind: UnitZoneHour}, Blocks: map[string]Block{}},
		BlockTarget, `{"measures":["speed"]}`)
	z = setBlock(z, BlockSelect, `{"rule":"bottom_n","n":5}`)
	got = fitWords(z, Facts{Columns: map[string][]string{"rides": {"pickup_zone", "fare"}}, Values: []string{"Harbourside", "Uptown"}})
	if !strings.Contains(got, "Harbourside, Tuesday and mornings") || strings.Contains(got, "does not learn") {
		t.Errorf("place and time words: %q", got)
	}
	finder := setBlock(Recipe{Title: "Forecast", Purpose: PurposeForecast, Unit: Unit{Kind: UnitZoneHour}, Blocks: map[string]Block{}}, BlockTrain, `{"model":"forecast@rides"}`)
	if got := fitWords(finder, Facts{Finders: []string{"forecast"}}); got != "" {
		t.Errorf("a finder recipe: %q", got)
	}
}

func TestFitNotesASelectThatPicksTheOtherWayThanTheTitle(t *testing.T) {
	r := setBlock(Recipe{Title: "Busiest hours in the next week", Purpose: PurposeForecast, Unit: Unit{Kind: UnitZoneHour}, Blocks: map[string]Block{}},
		BlockTarget, `{"measures":["rides","speed"]}`)
	r = setBlock(r, BlockSelect, `{"rule":"peak"}`)
	if got := fitWords(r, Facts{}); !strings.Contains(got, "also picks the slowest") {
		t.Errorf("%q", got)
	}
}

func TestFitReadsATitleWordTheDataHoldsAsACodeOrASign(t *testing.T) {
	sel := `{"rule":"top_n","n":5}`
	lines := setBlock(setBlock(Recipe{Title: "Sales lines that are refunded", Purpose: PurposeClassify, Unit: Unit{Kind: UnitOrder}, Blocks: map[string]Block{}},
		BlockSelect, sel), BlockTarget, `{"label":"column","condition":"amount < 0"}`)
	if got := fitWords(lines, Facts{Columns: map[string][]string{"sales": {"amount", "item"}}}); strings.Contains(got, "refunded") {
		t.Errorf("a below-zero target reads as a refund: %q", got)
	}
	cash := setBlock(setBlock(Recipe{Title: "Cash trips that tip well", Purpose: PurposeClassify, Unit: Unit{Kind: UnitTrip}, Blocks: map[string]Block{}},
		BlockSelect, sel), BlockTarget, `{"label":"column","condition":"tip > 2"}`)
	facts := Facts{Columns: map[string][]string{"trips": {"pay_code", "tip"}}}
	if got := fitWords(cash, facts); !strings.Contains(got, "cash") {
		t.Errorf("a word the data does not hold is still a gap: %q", got)
	}
	facts.Words = []string{"cash"}
	if got := fitWords(cash, facts); strings.Contains(got, "cash") {
		t.Errorf("a code label the data holds is not a gap: %q", got)
	}
}

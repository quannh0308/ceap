package analyst

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func finderIdea(kind, expect string, f FinderRead) Idea {
	return Idea{Claim: "The model found it.", Kind: kind, Checks: []Check{{Finder: &f, Expect: expect}}}
}

func TestForecastRead(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.on([][]string{{"1400", "1510", "168"}}, `"ds_nyc_yellow__find_forecast"`, "_dataset_version = 2", "judge_passed", "measure = 'rides'", "CAST(series AS varchar) = '237'")
	f := FinderRead{Finder: FinderForecast, Dataset: "nyc_yellow", Measure: "rides", Filters: []askceap.Filter{eq("series", "237")}}
	if got := checkOne(t, k, finderIdea(KindForecast, ExpectUp, f)); got.Verdict != VerdictHeld || !strings.Contains(got.Text, "+7.9%") {
		t.Fatalf("want held at +7.9%%, got %+v", got)
	}
	if got := checkOne(t, k, finderIdea(KindForecast, ExpectDown, f)); got.Verdict != VerdictDidNotHold {
		t.Fatalf("want did not hold, got %+v", got)
	}
	f.Measure = ""
	if got := checkOne(t, k, finderIdea(KindForecast, ExpectUp, f)); got.Verdict != VerdictCannotCheck {
		t.Fatalf("a forecast read needs a measure, got %+v", got)
	}
}

func TestFinderReadsRefuseKeysAndOtherDatasets(t *testing.T) {
	k := checker(taxiScope(), newRunner())
	for name, f := range map[string]FinderRead{
		"key column":    {Finder: FinderAnomaly, Dataset: "nyc_yellow", Filters: []askceap.Filter{eq("entity_key", "card-117")}},
		"other dataset": {Finder: FinderAnomaly, Dataset: "card_history"},
		"bad op":        {Finder: FinderAnomaly, Dataset: "nyc_yellow", Filters: []askceap.Filter{{Column: "entity_kind", Op: "!=", Value: "x"}}},
		"no output":     {Finder: FinderAnomaly, Dataset: "nyc_yellow"},
	} {
		if got := checkOne(t, k, finderIdea(KindFlag, ExpectUp, f)); got.Verdict != VerdictCannotCheck {
			t.Fatalf("%s: want cannot check, got %+v", name, got)
		}
	}
}

func TestFlagReadComparesLabelShares(t *testing.T) {
	r := newRunner()
	k := checker(cardScope("card_history"), r)
	r.on([][]string{{"0.0042", "0.4", "6139", "25"}}, `"ds_card_history__find_anomalies"`, "entity_key IS NULL", "row_kind = 'entity_summary'")
	f := FinderRead{Finder: FinderAnomaly, Dataset: "card_history", Filters: []askceap.Filter{eq("entity_kind", "card")}}
	if got := checkOne(t, k, finderIdea(KindFlag, ExpectUp, f)); got.Verdict != VerdictHeld {
		t.Fatalf("want held, got %+v", got)
	}
	r.rules = nil
	r.on([][]string{{"0.0042", "0.667", "120", "3"}}, `"ds_card_history__find_anomalies"`)
	if got := checkOne(t, k, finderIdea(KindFlag, ExpectUp, f)); got.Verdict != VerdictCannotCheck {
		t.Fatalf("3 flagged entities are too few to check, got %+v", got)
	}
}

func TestGroupReadIsARepeatOfTheBrief(t *testing.T) {
	r := newRunner()
	k := checker(cardScope("card_history"), r)
	r.on([][]string{{"0", "40", `{"night_share":0.6}`}, {"1", "50", `{"night_share":0.1}`}, {"2", "30", `{"night_share":0.2}`}, {"3", "x", "{}"}},
		`"ds_card_history__find_segments"`, "row_kind = 'group'")
	f := FinderRead{Finder: FinderSegments, Dataset: "card_history", Measure: "night_share", Filters: []askceap.Filter{eq("group_id", 0)}}
	got := checkOne(t, k, finderIdea(KindGroup, ExpectUp, f))
	if got.Verdict != VerdictRepeat || got.Novel || got.Effect < 3 {
		t.Fatalf("want a repeat of the brief's centres, got %+v", got)
	}
	f.Filters[0].Value = 9
	if got := checkOne(t, k, finderIdea(KindGroup, ExpectUp, f)); got.Verdict != VerdictCannotCheck {
		t.Fatalf("an unknown group cannot be checked, got %+v", got)
	}
	f.Filters = nil
	if got := checkOne(t, k, finderIdea(KindGroup, ExpectUp, f)); got.Verdict != VerdictCannotCheck {
		t.Fatalf("a group read needs its group, got %+v", got)
	}
}

func TestPartReadIsAShareOfTheChange(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.on([][]string{{"-4", "100", "80"}}, `"ds_nyc_yellow__find_changes" p JOIN`, "p._dataset_version = 2", "p.judge_passed", "p.measure = 'rides'",
		"CAST(p.dimension AS varchar) = 'place'", "CAST(p.value AS varchar) = '237'")
	f := FinderRead{Finder: FinderChanges, Dataset: "nyc_yellow", Measure: "rides", Filters: []askceap.Filter{eq("dimension", "place"), eq("value", "237")}}
	got := checkOne(t, k, finderIdea(KindContribution, ExpectDown, f))
	if got.Verdict != VerdictHeld || got.Effect > -0.19 {
		t.Fatalf("want a held part of -20%% of the change, got %+v", got)
	}
	if got := checkOne(t, k, finderIdea(KindContribution, ExpectUp, f)); got.Verdict != VerdictDidNotHold {
		t.Fatalf("want did not hold, got %+v", got)
	}
}

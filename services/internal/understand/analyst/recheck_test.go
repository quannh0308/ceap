package analyst

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func sharePlan(measure string, filters ...askceap.Filter) Check {
	return Check{Expect: ExpectUp, Plan: &askceap.Plan{Measures: []askceap.Measure{{Name: "x", Measure: measure}}, Filters: filters}}
}

func TestAShareClaimReadOnTheShareOfAThingItDoesNotNameIsNotTested(t *testing.T) {
	cases := []struct {
		claim, shareOf string
		tested         bool
	}{
		{"Express orders grow as a share of all orders", "returned", false},
		{"The return rate on express orders rises", "returned", true},
		{"The churn rate of new subscribers rises", "churned", true},
		{"Flagged payments rise as a share of all payments", "is_flagged", true},
		{"Card payments grow as a share of all payments", "card", true},
		{"Weekend rides grow as a share of all rides", "", true},
	}
	for _, c := range cases {
		why := shareUnnamed(c.claim, []Outcome{{Measure: "share:x/rows", ShareOf: c.shareOf}})
		if (why == "") != c.tested {
			t.Fatalf("%q on the share of %q: tested=%v, got %q", c.claim, c.shareOf, c.tested, why)
		}
	}
}

func TestAStoredHeldIdeaOnTheShareOfAnotherThingIsTakenBackAndOneOnItsOwnShareStays(t *testing.T) {
	items := []Result{
		{Claim: "Express orders grow as a share of all orders from week 1", Kind: KindTrend, Verdict: VerdictHeld, Novel: true,
			Checks: []Check{sharePlan("share:outcome/rows", askceap.Filter{Column: "ship_mode", Op: "=", Value: "express"})},
			Text:   "Share where ship mode is express went from 2.0% for 2024-01 to 3.0% for 2024-06 (+50.0%)."},
		{Claim: "The return rate on express orders rises from week 1", Kind: KindTrend, Verdict: VerdictHeld, Novel: true,
			Checks: []Check{sharePlan("share:outcome/rows")},
			Text:   "Return rate went from 2.0% for 2024-01 to 3.0% for 2024-07 (+50.0%)."},
	}
	hits := Recheck(items, "returned")
	if _, ok := hits[0]; !ok || items[0].Verdict != VerdictCannotCheck || items[0].Novel || !strings.Contains(items[0].Reason, "share of returned") {
		t.Fatalf("the express share read on returns must be taken back: %v %+v", hits, items[0])
	}
	if _, ok := hits[1]; ok || items[1].Verdict != VerdictHeld {
		t.Fatalf("the return rate claim reads its own share: %v %+v", hits, items[1])
	}
}

func TestTwoHeldIdeasOnOneSetOfNumbersAreOneIdea(t *testing.T) {
	text := "Orders went from 1,000 for 2024-01 to 1,500 for 2024-06 (+50.0%)."
	items := []Result{
		{Claim: "Orders grow", Verdict: VerdictHeld, Novel: true, Text: text},
		{Claim: "Order volume rises", Verdict: VerdictHeld, Novel: true, Text: text},
	}
	Recheck(items, "")
	if items[0].Verdict != VerdictHeld || items[1].Verdict != VerdictRepeat || items[1].Novel {
		t.Fatalf("the second idea on the same numbers is a repeat: %+v", items)
	}
}

func TestAnOlderUnscaledBarIsReadUnderTodaysScaledBar(t *testing.T) {
	still := Result{Claim: "Sessions grow", Verdict: VerdictDidNotHold, Effect: 0.10, MinEffect: 1.5,
		Text: "Sessions went from 100 for 2024-01 to 110 for 2024-04 (+10.0%).", Reason: "the change of +10.0% is under the 150.0% bar"}
	flips := Result{Claim: "Visits grow", Verdict: VerdictDidNotHold, Effect: 0.60, MinEffect: 1.5,
		Text: "Visits went from 100 for 2024-01 to 160 for 2024-04 (+60.0%).", Reason: "the change of +60.0% is under the 150.0% bar"}
	items := []Result{still, flips}
	hits := Recheck(items, "")
	if items[0].Verdict != VerdictDidNotHold || !strings.Contains(items[0].Reason, "scaled to 3 months") {
		t.Fatalf("an idea still under the scaled bar keeps its verdict with today's reason: %+v", items[0])
	}
	if _, ok := hits[1]; !ok || items[1].Verdict != VerdictCannotCheck || !strings.Contains(items[1].Reason, "judged again") {
		t.Fatalf("an idea over today's bar reads as out of date: %v %+v", hits, items[1])
	}
}

func TestAStoredFailureReadsOnceInPlainWords(t *testing.T) {
	cases := map[string]string{
		`the plan's result is not a number: strconv.ParseFloat: parsing "": invalid syntax strconv.ParseFloat: parsing "": invalid syntax`: "the plan's result is not a number",
		"the plan is refused: plan refused: a base table has no grain":                                                                     "the plan is refused: a base table has no grain",
	}
	for in, want := range cases {
		if got := PlainReason(in); got != want {
			t.Fatalf("PlainReason(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAFilterReadsAsAClauseAndOneTheSubjectSaysIsDropped(t *testing.T) {
	cases := map[string]string{
		"Night rides where extra = night went from 1 for 2024-01 to 2 for 2024-02":                                                          "Night rides went from 1 for 2024-01 to 2 for 2024-02",
		"Weekend night visits where day type = weekend and shift = night went from 1":                                                       "Weekend night visits went from 1",
		"Rows where band = t1 went from 5 for day 1 to 9 for day 2, against 4% for rows where band = t2":                                    "Rows where band is t1 went from 5 for day 1 to 9 for day 2, against 4% for rows where band is t2",
		"Orders where basket_size >= 3 went from 10":                                                                                        "Orders where basket size is at least 3 went from 10",
		"Rows where hour between [0 5] and kind = WARN went from 30,509, against -98.9% for rows where hour between [8 17] and kind = WARN": "Rows where hour is 0 to 5 and kind is WARN went from 30,509, against -98.9% for rows where hour is 8 to 17 and kind is WARN",
		"Kind where the type is transfer went from 0.3%":                                                                                    "Kind where the type is transfer went from 0.3%",
	}
	for in, want := range cases {
		if got := SayFilters(in); got != want {
			t.Fatalf("SayFilters(%q)\n got %q\nwant %q", in, got, want)
		}
	}
}

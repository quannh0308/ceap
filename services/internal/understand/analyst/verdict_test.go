package analyst

import (
	"strings"
	"testing"
)

func outcome(first, last float64, against *float64, words string) Outcome {
	return Outcome{Measure: "rows", FirstAt: "2015-01", LastAt: "2015-06", First: first, Last: last, FirstRows: 1000, LastRows: 1000, Against: against, AgainstWords: words}
}

func ptr(v float64) *float64 { return &v }

func TestOneRuleWritesTheVerdictAndItsReasonFromTheSameNumbers(t *testing.T) {
	cases := []struct {
		name, claim, expect string
		o                   Outcome
		verdict, reason     string
	}{
		{"both fell, claim says grows faster", "Late rides grow faster than early rides", ExpectUp, outcome(1000, 994, ptr(-0.057), "early rides"), VerdictDidNotHold, "it fell 0.6%, so it did not rise"},
		{"flat against a rise", "Small amounts rise faster than large amounts", ExpectUp, outcome(1000, 1000.4, ptr(0.285), "large amounts"), VerdictDidNotHold, "it did not change (0.0%), so it did not rise"},
		{"rose less than the other", "Group a grows faster than group b", ExpectUp, outcome(1000, 1100, ptr(0.3), "group b"), VerdictDidNotHold, "it rose 10.0%, against +30.0% for group b, so its change was lower, not higher"},
		{"fell less, claimed as fell less", "Night rides fell less than day rides", ExpectUp, outcome(1000, 950, ptr(-0.2), "day rides"), VerdictHeld, ""},
		{"trend claim and expect disagree: the claim's words win", "Rows fell", ExpectUp, outcome(1000, 800, nil, ""), VerdictHeld, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v, why := verdictOf(c.claim, &Check{Expect: c.expect}, &c.o, barRead{value: DefaultMinEffect})
			if v != c.verdict || !strings.HasPrefix(why, c.reason) {
				t.Fatalf("got %s %q, want %s %q", v, why, c.verdict, c.reason)
			}
		})
	}
}

func TestAYearOnYearBarIsScaledToTheSpanTheCheckRead(t *testing.T) {
	o := Outcome{FirstAt: "2016-09", LastAt: "2016-12"}
	b := scaleBar(2.128, true, &o)
	if !b.scaled || b.value < 0.32 || b.value > 0.34 || !strings.Contains(b.under(0.179), "scaled to 3 months") {
		t.Fatalf("a 212.8%% yearly band over 3 months: %+v %q", b, b.under(0.179))
	}
	year := Outcome{FirstAt: "2015", LastAt: "2016"}
	if b := scaleBar(0.15, true, &year); b.scaled || b.value != 0.15 {
		t.Fatalf("a 12-month span keeps the band: %+v", b)
	}
	days := Outcome{FirstAt: "2008-11-09", LastAt: "2008-11-10"}
	if b := scaleBar(0.5, true, &days); !b.scaled || b.value != DefaultMinEffect {
		t.Fatalf("a one-day span never falls under the default: %+v", b)
	}
	if got := keyWords("day", "0"); got != "day 0" {
		t.Fatalf("a bare number key reads with its unit: %q", got)
	}
	if got := keyWords("month", "2016-09"); got != "2016-09" {
		t.Fatalf("a month key reads as itself: %q", got)
	}
}

func TestAShareClaimCheckedOnACountIsNotTested(t *testing.T) {
	k := &Checker{}
	r := Result{Claim: "Clean rows grow as a share of all rows", Kind: KindTrend}
	o := outcome(11759658, 13858760, nil, "")
	k.judge(&r, []Check{{Expect: ExpectUp}}, []Outcome{o})
	if r.Verdict != VerdictCannotCheck || !strings.Contains(r.Reason, "read a count") {
		t.Fatalf("got %+v", r)
	}
}

// storedRun holds the shapes of ideas a run stored before the consistency check: the words and numbers as a page shows
// them, from four different kinds of data.
func storedRun() []Result {
	return []Result{
		{Claim: "Clean rows grow as a share of total rows", Verdict: VerdictHeld, Effect: 0.1785, MinEffect: 0.05, Text: "Clean share went from 11,759,658 for 2016-09 to 13,858,760 for 2016-12 (+17.9%)."},
		{Claim: "Trips keep growing", Verdict: VerdictDidNotHold, Effect: 0.1785, MinEffect: 2.128, Text: "Trips keep growing. Rides went from 11,759,658 for 2016-09 to 13,858,760 for 2016-12 (+17.9%).", Reason: "the change of 17.9% is under the 212.8% bar"},
		{Claim: "Night rides grow faster than day rides", Verdict: VerdictHeld, Effect: 0.05, MinEffect: 0.05, Text: "Night rides grow faster than day rides. Night rows went from 1,561,700 for 2015-01 to 1,551,669 for 2015-06 (-0.6%), against -5.7% for day rows."},
		{Claim: "Small mean amount rises faster than payment mean amount", Verdict: VerdictDidNotHold, Effect: -0.28, MinEffect: 0.05, Text: "Small mean went from 171,220 for 0 to 171,297 for 9 (+0.0%), against 28.5% for payment mean.", Reason: "it went down, not up"},
		{Claim: "Debit rows decline as a share of all rows", Verdict: VerdictHeld, Effect: -0.45, MinEffect: 0.05, Text: "Debit went from 4,379 for 0 to 2,409 for 9 (-45.0%)."},
	}
}

func TestTheConsistencyCheckFindsEveryVerdictItsNumbersContradict(t *testing.T) {
	hits := Consistent(storedRun())
	for i, want := range map[int]string{0: "share or rate", 2: "should rise and it fell 0.6%", 3: `"went down"`, 4: "share or rate"} {
		if !strings.Contains(hits[i], want) {
			t.Errorf("idea %d: %q, want %q", i, hits[i], want)
		}
	}
	if _, ok := hits[1]; ok || len(hits) != 4 {
		t.Errorf("hits %v: idea 1 agrees with its own numbers", hits)
	}
	same := []Result{storedRun()[1], storedRun()[1]}
	same[1].Verdict, same[1].Reason, same[1].Effect = VerdictHeld, "", 0.1785
	same[1].MinEffect = 0.05
	if hits := Consistent(same); !strings.Contains(hits[1], "same numbers") {
		t.Errorf("two ideas on the same numbers with opposite verdicts: %v", hits)
	}
}

func TestReviewTakesBackAContradictionAndCountsItAsNotChecked(t *testing.T) {
	items := storedRun()
	if n := Review(items); n != 4 {
		t.Fatalf("took back %d", n)
	}
	c := Count(items)
	if c.NovelHeld != 0 || c.Cannot != 4 || !strings.HasPrefix(items[2].Reason, SelfCheckPrefix) {
		t.Fatalf("counts %+v, reason %q", c, items[2].Reason)
	}
}

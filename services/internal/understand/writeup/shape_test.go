package writeup

import (
	"slices"
	"strings"
	"testing"
)

func TestASkipReasonIsNeverALearntLine(t *testing.T) {
	c := newComposition(&Inputs{Family: "f"}, writtenAt)
	kept := c.keep(skipFacts([]Skip{{Finder: "segments", Reason: "No groups: CEAP keeps no profile per place yet."}}), "k")
	if len(kept) != 0 || len(c.rec.Dropped) != 1 || !strings.Contains(c.rec.Dropped[0].Reason, "did not do") {
		t.Fatalf("kept %+v dropped %+v", kept, c.rec.Dropped)
	}
}

func TestALineThatAnnouncesACountMustListThatManyItems(t *testing.T) {
	for text, bad := range map[string]bool{
		"Three kinds of zones: High weekday rides at 00:00, high weekend rides at 01:00.":   true,
		"Three kinds of zones: a, b and c.":                                                 false,
		"Three kinds of zones: a, b; c, d; and e, f.":                                       false,
		"Two kinds of houses: warm ones.":                                                   true,
		"The top 15 of 262 zones hold 47.2% of weekday rides (25,653,405 of 54,379,602).":   false,
		"Churned by tenure band: 36.7% at tenure 1-12 (245), 7.6% at tenure 13-24 (2,030).": false,
	} {
		if got := CountMismatch(text) != ""; got != bad {
			t.Errorf("%q: mismatch %v, want %v", text, got, bad)
		}
	}
	long := newFact("finding:segments", "finding", SectionLearnt, "Three kinds of zones: a weekday, b weekend; c weekend, d weekday; and e weekday, f weekend.")
	long.Score = 1
	var dropped []string
	got := pickLearnt(nil, []Fact{long}, func(fs []Fact) bool { return len(fs) == 0 || wordCount(fs[len(fs)-1].Text) <= 8 }, func(_, why string) { dropped = append(dropped, why) })
	if len(got) != 0 || len(dropped) != 1 || !strings.Contains(dropped[0], "says 3 but lists 2") {
		t.Fatalf("got %+v dropped %v", got, dropped)
	}
}

func TestTwoLinesAboutTheSameGroupKeepOnlyTheFirst(t *testing.T) {
	a := newFact("asked:band", "answer", SectionLearnt, "The price range with the highest share of total price is 1 to 10, which is 51.9% of the price, from 801,606 rows.")
	b := newFact("story:band", "story", SectionLearnt, "The most common price band is 1 to 10, with 75.1% of order lines (801,606 of 1,067,371).")
	c := newFact("story:median", "story", SectionLearnt, "The median price is 2.10 and the 99th percentile is 19.95 across 1,067,371 lines.")
	a.Score, b.Score, c.Score = 3, 2, 1
	var dropped []string
	got := pickLearnt(nil, []Fact{a, b, c}, func([]Fact) bool { return true }, func(key, why string) { dropped = append(dropped, key+" "+why) })
	if len(got) != 2 || got[0].Key != "asked:band" || got[1].Key != "story:median" {
		t.Fatalf("got %+v", got)
	}
	if len(dropped) != 1 || !strings.Contains(dropped[0], "story:band") || !strings.Contains(dropped[0], "801,606") {
		t.Fatalf("dropped %v", dropped)
	}
}

func TestARewordingThatPartsAValueFromItsLabelFailsAndTheSlotsKeepItemsApart(t *testing.T) {
	f := newFact("story:tenure", "story", SectionLearnt, "Churned by tenure band: 36.7% at tenure 1-12 (245), 7.6% at tenure 13-24 (2,030), 5.7% at tenure 25-48 (2,725).")
	s := cutSlots("f2", f.Text)
	for _, sl := range s.Slots {
		if strings.Contains(sl.Phrase, "), ") {
			t.Fatalf("slot %q runs into the next item", sl.Phrase)
		}
	}
	bad := "Churned by tenure band: 36.7% at tenure 1-12 (245), 7.6%, 13-24 (2,030), 5.7% at tenure 25-48 (2,725)."
	if got := checkFilled(bad, []*Fact{&f}, false); !slices.Contains(got, CheckListItems) {
		t.Fatalf("%v", got)
	}
	if got := checkFilled(f.Text, []*Fact{&f}, false); slices.Contains(got, CheckListItems) {
		t.Fatalf("the code text fails its own shape: %v", got)
	}
}

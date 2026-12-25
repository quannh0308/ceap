package writeup

import (
	"slices"
	"testing"
)

func TestAWordThatRepeatsTheEdgeOfItsSlotFailsTheStutterCheck(t *testing.T) {
	f := &Fact{ID: "c3", Slots: []Slot{{Name: "c3.s1", Phrase: "fell on 121"}, {Name: "c3.s2", Phrase: "365 days in"}}}
	facts := map[string]*Fact{"c3": f}
	if !stutters("Rain on {c3.s1} of {c3.s2}", facts) {
		t.Fatal("a word before a slot that starts with it again was not caught")
	}
	if !stutters("Rain {c3.s1} of {c3.s2} in 2025", facts) {
		t.Fatal("a word after a slot that ends with it again was not caught")
	}
	if stutters("Rain {c3.s1} of {c3.s2} 2025", facts) {
		t.Fatal("a clean line failed the stutter check")
	}
	r := render("Rain on {c3.s1} of {c3.s2} 2025.", facts, false)
	if !slices.Contains(r.Failed, CheckStutter) {
		t.Fatalf("render did not fail the stutter check: %v", r.Failed)
	}
}

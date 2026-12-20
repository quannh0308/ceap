package home

import "testing"

func TestTallyCountsDataAndBusinessActionsInOneSentence(t *testing.T) {
	tally := TallyActions([]Action{{State: StateSuggested}, {State: StateRunning}})
	for _, s := range []string{StateAccepted, StateWaitingForData, StateExample, "suggested"} {
		tally.Add(s)
	}
	tally.Stopped = "The data stopped on 31 Dec 2016, so its plans are worked examples."
	want := "6 actions: 1 accepted, 1 running, 1 test waits for new data, 3 wait for a person. The data stopped on 31 Dec 2016, so its plans are worked examples."
	if got := tally.Text(); got != want {
		t.Fatalf("Text() = %q, want %q", got, want)
	}
	if tally.Started() != 3 || tally.Example != 1 {
		t.Fatalf("Started() = %d, Example = %d", tally.Started(), tally.Example)
	}
	if (Tally{}).Text() != "No action yet." {
		t.Fatal("an empty tally must say no action yet")
	}
}

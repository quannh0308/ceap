package findings

import (
	"testing"
	"time"
)

func passedRuns(finders ...string) []Run {
	var out []Run
	for _, f := range finders {
		out = append(out, Run{Dataset: "d", Version: 1, Finder: f, RunID: "r", State: stateSucceeded, Judge: &Judge{Passed: true}})
	}
	return out
}

func texts(f Findings) map[string]string {
	out := map[string]string{}
	for _, it := range f.Items {
		out[it.Finder] = it.Text
	}
	return out
}

func TestTheCardFraudShareReadsAsFraudRows(t *testing.T) {
	out := Outputs{Label: "is fraud", Unusual: &Unusual{HasEntity: true, EntityKind: "card", Flagged: 7, Eligible: 6139, LabelShare: 4.0 / 7, HasLabels: true}}
	got := texts(Build(passedRuns(Anomalies), out, nil))[Anomalies]
	if want := "7 of 6,139 cards look unusual; 4 of them have fraud rows."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestTheTelcoLargestUnusualHourNamesItsLevelLines(t *testing.T) {
	at := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	out := Outputs{Unusual: &Unusual{HasTime: true, TimeFlags: 55, Series: "WARN at 0", At: at, Value: 13, Expected: 2.5}}
	got := texts(Build(passedRuns(Anomalies), out, nil))[Anomalies]
	if want := "55 unusual hours; the largest: WARN lines on 1 Jan 2025 at 00:00, 13 against 2.5 expected."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

func TestFinCountsItsAccountsNotCards(t *testing.T) {
	out := Outputs{Unusual: &Unusual{HasEntity: true, EntityKind: "account", Flagged: 8, Eligible: 4500}}
	f := Build(passedRuns(Anomalies), out, nil)
	if got := texts(f)[Anomalies]; got != "8 of 4,500 accounts look unusual." || f.Items[0].Chip != "Unusual accounts" {
		t.Fatalf("got %q chip %q", got, f.Items[0].Chip)
	}
}

func TestARawCodeValueReadsWithItsColumnMeaning(t *testing.T) {
	change := &Change{Measure: "rows", Grain: "month", At: time.Date(1993, 12, 1, 0, 0, 0, 0, time.UTC), Before: 100, After: 355.3,
		Dimension: "type", Part: "VYDAJ", PartValue: 166.5, HasPart: true}
	meanings := map[string]string{"type": "Type of transaction (income, expense, withdrawal)."}
	got := texts(Build(passedRuns(Changes), Outputs{Change: change, Meanings: meanings}, nil))[Changes]
	if want := "Rows rose 255.3% from Dec 1993: on average 100 a day before it, since the start of the data, and 355 a day after it, until the end of the data; the type of transaction VYDAJ holds 65.2% of the change."; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	got = texts(Build(passedRuns(Changes), Outputs{Change: change}, nil))[Changes]
	if want := "Rows rose 255.3% from Dec 1993: on average 100 a day before it, since the start of the data, and 355 a day after it, until the end of the data; the type VYDAJ holds 65.2% of the change."; got != want {
		t.Fatalf("no meaning: got %q", got)
	}
}

func TestCodeValuesAndMeaningNouns(t *testing.T) {
	for _, c := range []struct{ column, value, meaning, want string }{
		{"type", "Online Transaction", "", "Online Transaction"},
		{"", "VYDAJ", "", "VYDAJ"},
		{"level", "WARN", "The severity level.", "the severity level WARN"},
		{"k_symbol", "SIPO", "A very long meaning that runs on past five words of text.", "the k symbol SIPO"},
	} {
		if got := codeValue(c.column, c.value, map[string]string{c.column: c.meaning}); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.column, c.value, got, c.want)
		}
	}
}

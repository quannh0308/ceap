package health

import "testing"

func TestAPlantedShiftReadsInPlainWords(t *testing.T) {
	got := ReplayWords("planted: +5 days on days_to_delivery for orders in SP, on the 2018-08 version")
	if got != "planted: a test copy where CEAP added 5 days to the days from purchase to delivery on purpose for orders in SP, on the 2018-08 version" {
		t.Fatalf("got %q", got)
	}
	if ReplayWords("replayed monthly") != "replayed monthly" {
		t.Fatal("a plain replay label stays")
	}
}

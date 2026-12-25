package main

import (
	"strings"
	"testing"
)

func TestTheExportGetsWorkersAndATimeLimitFromItsRowsAndColumns(t *testing.T) {
	cases := []struct {
		name            string
		rows, cols      int64
		workers, minute int
	}{
		{"small", 1_056_320, 6, 2, 30},
		{"tlc_slice", 47_305_026, 13, 4, 43},
		{"tlc_yellow, which timed out on 2 workers and 30 minutes", 77_072_751, 9, 4, 55},
	}
	for _, c := range cases {
		got, err := exportSizeOf(c.rows, c.rows*c.cols)
		if err != nil || got.Workers != c.workers || got.TimeoutMinutes != c.minute {
			t.Fatalf("%s: want %d workers and %d minutes, got %+v %v", c.name, c.workers, c.minute, got, err)
		}
		if got.TimeoutMinutes*60 < 2*got.EstimateSeconds {
			t.Fatalf("%s: the time limit %d min leaves no room over the %d s estimate", c.name, got.TimeoutMinutes, got.EstimateSeconds)
		}
	}
}

func TestAnExportPastEightHoursIsRefusedBeforeItStarts(t *testing.T) {
	_, err := exportSizeOf(20_000_000_000, 20_000_000_000*20)
	if err == nil || !strings.Contains(err.Error(), "20,000,000,000 rows of 20 columns") || !strings.Contains(err.Error(), "at most 160 minutes on at most 40 workers") {
		t.Fatalf("want a refusal with the size and the limit, got %v", err)
	}
}

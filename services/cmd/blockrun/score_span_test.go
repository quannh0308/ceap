package main

import (
	"testing"
	"time"
)

func TestAForecastOfPastHoursSaysWhichHoursItCoversAndThatTheDataEnded(t *testing.T) {
	units := []Unit{{At: "2017-01-07T23:00:00Z"}, {At: "2017-01-01T00:00:00Z"}}
	got := forecastSpanWords(units, "2016-12-31 23:00:00.000", time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC))
	want := "for 1 Jan 2017 00:00 to 7 Jan 2017 23:00, the hours after the data ended on 31 Dec 2016 23:00, not the days ahead"
	if got != want {
		t.Fatalf("%q", got)
	}
	if got := forecastSpanWords(units, "2016-12-31 23:00:00.000", time.Date(2016, 12, 31, 23, 30, 0, 0, time.UTC)); got != "for 1 Jan 2017 00:00 to 7 Jan 2017 23:00" {
		t.Fatalf("%q", got)
	}
}

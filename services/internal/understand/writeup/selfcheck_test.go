package writeup

import "testing"

func TestALearntLineWhoseOnlyNumbersAreDatesSaysNoValue(t *testing.T) {
	cases := map[string]bool{
		"The forecast covers 1 Jan 2025 to 7 Jan 2025, the days just after the data ends.": true,
		"Bookings peak in 2023-05 and fall by 2023-09.":                                    true,
		"Bookings peak at 2,400 in 2023-05.":                                               false,
		"The busiest hour is Mon 3 Jan at 18:00, with 797 rides expected.":                 false,
		"Most orders ship by road.":                                                        false,
	}
	for text, want := range cases {
		if got := OnlyDates(text); got != want {
			t.Fatalf("OnlyDates(%q) = %v, want %v", text, got, want)
		}
	}
}

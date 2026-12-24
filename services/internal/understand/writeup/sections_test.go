package writeup

import "testing"

func TestVersionNameDoesNotRepeatTheFamilyWords(t *testing.T) {
	noaa := &Inputs{Family: "noaa_2023", Name: "Noaa 2023", Tables: []Table{{Name: "noaa_2023"}, {Name: "weather_central_park"}}}
	if got := versionName(noaa, noaa.Tables[0]); got != "Noaa 2023" {
		t.Errorf("noaa = %q", got)
	}
	fin := &Inputs{Family: "fin_disp", Name: "Fin", Tables: []Table{{Name: "fin_trans"}, {Name: "fin_disp"}}}
	if got := versionName(fin, fin.Tables[0]); got != "Fin trans" {
		t.Errorf("fin = %q", got)
	}
	card := &Inputs{Family: "card_history", Name: "Card history", Tables: []Table{{Name: "card_history"}}}
	if got := versionName(card, card.Tables[0]); got != "Card history" {
		t.Errorf("card = %q", got)
	}
}

// A span of a few days reads by its days, never as a whole month; a longer one in one month names it once.
func TestMonthRangeNamesOneMonthOnce(t *testing.T) {
	if got := monthRange("2008-11-09", "2008-11-11"); got != "over 3 days, 9 to 11 Nov 2008" {
		t.Errorf("short span = %q", got)
	}
	if got := monthRange("2008-01-01", "2008-03-30"); got != "Jan 2008 to Mar 2008" {
		t.Errorf("months = %q", got)
	}
	if got := monthRange("2016-09-04", "2018-10-17"); got != "Sep 2016 to Oct 2018" {
		t.Errorf("two months = %q", got)
	}
}

func TestASmallBuiltItemReadsInKBAndAnUnknownSizeReadsNothing(t *testing.T) {
	for bytes, want := range map[int64]string{0: "", 400: "1 KB", 2_048: "2 KB", 21_000_000: "21 MB", 3_400_000_000: "3.4 GB"} {
		if got := size(bytes); got != want {
			t.Errorf("size(%d) = %q, want %q", bytes, got, want)
		}
	}
}

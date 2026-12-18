package cube

import (
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func TestTheFederalHolidaysOf2011To2016AreTheDaysTheyAreKept(t *testing.T) {
	h, err := FederalHolidays("2011-01-01", "2016-12-31")
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 59 {
		t.Fatalf("got %d holidays, want 59: New Year 2011 was kept on 2010-12-31", len(h))
	}
	for _, want := range []Holiday{
		{"2012-01-02", "New Year's Day"},
		{"2015-07-03", "Independence Day"},
		{"2016-05-30", "Memorial Day"},
		{"2016-11-24", "Thanksgiving Day"},
		{"2016-12-26", "Christmas Day"},
		{"2012-11-12", "Veterans Day"},
		{"2014-10-13", "Columbus Day"},
	} {
		if !slices.Contains(h, want) {
			t.Fatalf("missing %+v", want)
		}
	}
	if slices.ContainsFunc(h, func(x Holiday) bool { return strings.HasPrefix(x.Name, "Juneteenth") }) {
		t.Fatal("Juneteenth is a federal holiday from 2021 only")
	}
	if _, err := FederalHolidays("2016-13-01", "2016-12-31"); err == nil {
		t.Fatal("a bad date passed")
	}
}

func holidayCube(t *testing.T) *fakeCube {
	c := enrichedCube(t)
	days := make([]readout.Row, 0, 42)
	for _, r := range weatherDays() {
		days = append(days, r[:6])
	}
	c.answers = append([]answer{{[]string{"grain = 'day'", "ORDER BY day"}, days}}, c.answers...)
	return c
}

func holidaysLoaded(ids ...string) map[string]Enriched {
	out := loaded(append(ids, SourceHolidays)...)
	e := out[SourceHolidays]
	e.Holidays = []Holiday{{"2014-01-04", "A"}, {"2014-01-05", "B"}, {"2014-02-04", "C"}, {"2014-02-05", "D"}, {"2014-02-06", "E"}}
	out[SourceHolidays] = e
	return out
}

func TestTheHolidayQuestionNeedsTheHolidayTableAndAnswersOnceItIsLoaded(t *testing.T) {
	before := asked(t, askEnriched(t, nil, nil), "holiday_rides")
	if before.Question.Readiness != NeedsEnrichment || !strings.Contains(before.Answer.Text, "no holiday calendar") {
		t.Fatalf("without the table %+v", before)
	}
	p, ok := proposal(askEnriched(t, nil, nil), SourceHolidays)
	if !ok || p.Source.License != "public domain" || p.Unlocks[0].QuestionID != "holiday_rides" || p.OverlapMonths != 72 {
		t.Fatalf("holiday proposal %+v", p)
	}
	ctx := t.Context()
	qs, err := Engine(ctx, holidayCube(t), Ask{Plan: enginePlan(), State: State{Rows: 962_681_221, At: "x"}, Enriched: holidaysLoaded(SourceWeather)})
	if err != nil {
		t.Fatal(err)
	}
	checkAsked(t, qs)
	h := asked(t, qs, "holiday_rides")
	for _, want := range []string{"holds 5 federal holidays", "5 of them fall on a weekday", "The largest drop in rides was -31.2% on C (2014-02-04)"} {
		if h.Question.Readiness != ReadyNow || !strings.Contains(h.Answer.Text, want) {
			t.Fatalf("holiday answer %q lacks %q", h.Answer.Text, want)
		}
	}
	w := asked(t, qs, "weather_rides")
	if strings.Contains(w.Answer.Text, "of snow") || !strings.Contains(w.Answer.Text, "joins on 42 days of the data. The 5 federal holidays among them are left out.") || !strings.Contains(strings.Join(w.Answer.Limits, " "), "5 federal holidays are left out") ||
		!slices.Contains(w.Question.Enrichment, SourceHolidays) {
		t.Fatalf("weather without the holidays %q %v", w.Answer.Text, w.Answer.Limits)
	}
}

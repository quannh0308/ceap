package askceap

import (
	"context"
	"strings"
	"testing"
)

func yearPlan() Plan {
	return Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Filters: []Filter{{Column: "year", Op: "=", Value: "2016"}}, Limit: 1}
}

func yearRows(string) [][]string { return [][]string{{"131131805", "131131805"}} }

func TestTrapTheWordsNeverNameAPlaceThePlanDoesNotFilterOn(t *testing.T) {
	for _, words := range []string{"Manhattan had {rides} in {year_2016}.", "In {year_2016}, manhattan had {rides}.", "Queens saw {rides}.", "Midtown Center had {rides}."} {
		r := newRig(planReply(yearPlan()), words)
		r.runner.answers = yearRows
		ans, err := r.asker.Ask(context.Background(), call("How many rides were there in 2016?"))
		if err != nil || ans.State != StateAnswered {
			t.Fatalf("%q: %+v %v", words, ans, err)
		}
		low := strings.ToLower(ans.Text)
		if strings.Contains(low, "manhattan") || strings.Contains(low, "queens") || strings.Contains(low, "midtown") || !strings.Contains(ans.Text, "131,131,805 rides") {
			t.Fatalf("%q gave %q", words, ans.Text)
		}
	}
}

func TestTheWordsMayNameWhatThePlanFiltersOrGroupsOn(t *testing.T) {
	r := newRig(planReply(boroughPlan()), "Manhattan had {diff_rides} in {year_2016} than in {year_2015}.")
	ans, _ := r.asker.Ask(context.Background(), call("How many rides did Manhattan lose from 2015 to 2016?"))
	if !strings.HasPrefix(ans.Text, "Manhattan had") {
		t.Fatalf("a filtered place was refused: %q", ans.Text)
	}
	if err := CheckWords("There were 9 rides.", "the count of rows", Phrases{"rides": "9 rides"}, nil, nil, taxiScope()); err != nil {
		t.Fatal(err)
	}
}

func TestAStoredAnswerThatNamesAPlaceItsPlanDoesNotIsRewrittenOnReuse(t *testing.T) {
	r := newRig(planReply(yearPlan()), "{rides}.", planReply(yearPlan()))
	r.runner.answers = yearRows
	first, _ := r.asker.Ask(context.Background(), call("How many rides were there in 2016?"))
	bad := r.store.answers["nyc_yellow"+first.Key]
	bad.Text = "Manhattan had 131,131,805 rides in 2016."
	r.store.answers["nyc_yellow"+first.Key] = bad
	again, err := r.asker.Ask(context.Background(), call("Rides in 2016?"))
	if err != nil || again.ReusedFrom == nil || strings.Contains(again.Text, "Manhattan") || !strings.Contains(again.Text, "131,131,805 rides") {
		t.Fatalf("%+v %v", again, err)
	}
	if strings.Contains(r.store.answers["nyc_yellow"+first.Key].Text, "Manhattan") {
		t.Fatal("the stored answer kept the wrong text")
	}
}

func TestPlainWordsThatEndInSStartASentence(t *testing.T) {
	for _, text := range []string{"This is {rides}.", "Despite that, {rides}.", "Meanwhile {rides}."} {
		if err := CheckWords(FillCode(text, Phrases{"rides": "9 rides"}), "the count of rows", Phrases{"rides": "9 rides"}, nil, nil, taxiScope()); err != nil {
			t.Fatalf("%q: %v", text, err)
		}
	}
}

func TestAStoredQuestionThatLeavesOutTheAskedYearOrPlaceIsNotReused(t *testing.T) {
	stored := []StoredQuestion{{ID: "trip.borough.share", Text: "Which boroughs hold the weekday rides?", Text46: "Manhattan 90.7%."},
		{ID: "trip.change", Text: "Did rides change after the surcharge in 2015-01?", Text46: "Rides fell."}}
	for _, ask := range []struct{ text, qid string }{{"Manhattan rides in 2016", "trip.borough.share"}, {"Number of rides in 2015", "trip.change"}} {
		r := newRig(`{"kind":"question","questionId":"`+ask.qid+`"}`, planReply(yearPlan()), "{rides}.")
		r.runner.answers = yearRows
		c := call(ask.text)
		c.Questions = stored
		ans, err := r.asker.Ask(context.Background(), c)
		if err != nil || ans.QuestionID != "" {
			t.Fatalf("%q reused %s: %+v %v", ask.text, ask.qid, ans, err)
		}
	}
	c := call("Which boroughs hold the weekday rides?")
	c.Questions = stored
	if storedMismatch(c, "trip.borough.share") != "" {
		t.Fatal("an exact stored question was refused")
	}
}

func TestAQuestionAboutOneRiderIsDeclinedBeforeAnyPlan(t *testing.T) {
	for _, text := range []string{"How often did one rider ride in 2015?", "Show the trip count of passenger 99", "How many rides did rider 4412 take?"} {
		r := newRig(planReply(yearPlan()), "{rides}.")
		ans, err := r.asker.Ask(context.Background(), call(text))
		if err != nil || ans.State != StateCannot || r.model.calls != 0 {
			t.Fatalf("%q: %+v %v", text, ans, err)
		}
	}
	if aboutOne("How many rides in 2015?", taxiScope()) != "" || aboutOne("Average passenger count per ride", taxiScope()) != "" {
		t.Fatal("a question about all rides was read as about one rider")
	}
}

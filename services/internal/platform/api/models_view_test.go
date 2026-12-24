package api

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestAModelThatPassedItsGateBeatsItsBaseline(t *testing.T) {
	v := verdictOfMeasure(measure{words: aucWords(0.79, 0.72, "the simple rule"), model: 0.79, baseline: 0.72, higherBetter: true, passed: true})
	if *v.State != gen.ModelViewVerdictStateBeats {
		t.Fatalf("state %s", *v.State)
	}
	if !strings.HasPrefix(*v.Text, "It ranks 79 of 100 pairs the right way round; the simple rule ranks 72.") {
		t.Fatalf("text %q", *v.Text)
	}
}

func TestAModelNoBetterThanItsBaselineSaysItLoses(t *testing.T) {
	v := verdictOfMeasure(measure{model: 0.12, baseline: 0.10, higherBetter: false})
	if *v.State != gen.ModelViewVerdictStateLoses || !strings.Contains(*v.Text, "does no better than the baseline") {
		t.Fatalf("%s %q", *v.State, *v.Text)
	}
}

func TestABetterModelThatMissedItsBarIsEvenAndNamesTheBar(t *testing.T) {
	v := verdictOfMeasure(measure{words: "W.", model: 0.72, baseline: 0.66, higherBetter: true, failed: "top-10% gain < 10%"})
	if *v.State != gen.ModelViewVerdictStateEven || !strings.Contains(*v.Text, "not by enough to pass its check") {
		t.Fatalf("%s %q", *v.State, *v.Text)
	}
}

func TestExamplesAreCountsFromBothEndsOfTheScoreGroups(t *testing.T) {
	bins := []gen.ModelExampleGroup{}
	for i := range 10 {
		bins = append(bins, gen.ModelExampleGroup{Rows: ptrOf(int64(100 + i)), Chance: ptrOf(float64(i) / 10)})
	}
	ex := groupsOf(bins, "orders")
	if len(*ex.Top) != 3 || *(*ex.Top)[0].Rows != 109 || *(*ex.Bottom)[0].Rows != 100 {
		t.Fatalf("%+v", ex)
	}
	if !strings.Contains(*ex.Note, "never who") {
		t.Fatalf("note %q", *ex.Note)
	}
	if groupsOf(nil, "orders") != nil {
		t.Fatal("no bins drew examples")
	}
}

func TestAModelPageFlagsAChartWithNoPointsAndAMissingVerdict(t *testing.T) {
	row := &gen.ModelRow{Ref: "m@f", Name: "M", Verdict: "x"}
	v := &gen.ModelView{Ref: "m@f", Title: optionalText("M"), Chart: &gen.ModelViewChart{Kind: optionalText("gains"), Curve: &[]gen.ModelCurvePoint{}}}
	hits := modelViewHits(row, v)
	if len(hits) != 2 || !strings.Contains(hits[0], "no verdict") || !strings.Contains(hits[1], "no recorded points") {
		t.Fatalf("%q", hits)
	}
}

func TestALossTheRowDoesNotCarryIsFlaggedAndClearsOnceItDoes(t *testing.T) {
	v := &gen.ModelView{Ref: "m@f", Title: optionalText("M")}
	v.Verdict = verdictOfMeasure(measure{words: "It is off by 12.0%; last week is off by 10.0%.", model: 0.12, baseline: 0.10})
	row := &gen.ModelRow{Ref: "m@f", Name: "M", Verdict: "Live model.", Health: gen.ModelHealthLine{State: "healthy"}}
	if hits := modelViewHits(row, v); len(hits) != 2 {
		t.Fatalf("%q", hits)
	}
	row.VerdictState = ptrOf(gen.ModelRowVerdictStateLoses)
	row.Verdict = *v.Verdict.Text
	if hits := modelViewHits(row, v); len(hits) != 0 {
		t.Fatalf("%q", hits)
	}
}

func TestEveryEmptyBlockIsNamedWithWhy(t *testing.T) {
	v := gen.ModelView{Ref: "m", Verdict: &gen.ModelViewVerdict{}}
	fillAbsent(&v, map[string]string{"chart": "no curve"})
	got := map[string]string{}
	for _, a := range *v.Absent {
		got[*a.Block] = *a.Reason
	}
	if _, ok := got["verdict"]; ok || got["chart"] != "no curve" || got["lineage"] == "" {
		t.Fatalf("%v", got)
	}
}

func TestPluralAndRecipeLinks(t *testing.T) {
	for in, want := range map[string]string{"order": "orders", "company": "companies", "rides": "rides", "": "rows"} {
		if got := plural(in); got != want {
			t.Errorf("plural(%q) = %q", in, got)
		}
	}
	if recipeOfLink("/data/f/recipes/r1") != "r1" || recipeOfLink("/data/f/brain") != "" {
		t.Fatal("recipe link")
	}
}

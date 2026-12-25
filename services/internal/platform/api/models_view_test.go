package api

import (
	"encoding/json"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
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
	source := " These numbers are from model 2."
	if hits := modelViewHits(row, v); len(hits) != 2 {
		t.Fatalf("%q", hits)
	}
	row.VerdictState = ptrOf(gen.ModelRowVerdictStateLoses)
	row.Verdict = *v.Verdict.Text + source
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

func TestApplyViewPutsTheVerdictOnTheRowOnce(t *testing.T) {
	v := &gen.ModelView{Ref: "m@f", Kind: optionalText("classifier"), Predicts: optionalText("The order gets a bad review"), ForWhom: optionalText("orders"), UsedBy: &[]gen.ModelViewUse{{}}}
	v.Verdict = verdictOfMeasure(measure{words: aucWords(0.6, 0.65, "the simple rule"), model: 0.6, baseline: 0.65, higherBetter: true})
	row := &gen.ModelRow{Ref: "m@f", Verdict: "The rule decides. These numbers are from model 1."}
	applyView(row, v)
	applyView(row, v)
	if row.Verdict != "It ranks 60 of 100 pairs the right way round; the simple rule ranks 65. The rule decides. These numbers are from model 1." {
		t.Fatalf("verdict %q", row.Verdict)
	}
	if *row.VerdictState != gen.ModelRowVerdictStateLoses || *row.Kind != "classifier" || *row.Used != 1 || *row.Purpose != "The order gets a bad review, for each of the orders" {
		t.Fatalf("%+v", row)
	}
	if hits := modelViewHits(row, v); len(hits) != 0 {
		t.Fatalf("%q", hits)
	}
}

func TestTestWorkAndHiddenRecipeModelsFoldAway(t *testing.T) {
	live := map[string][]liveRecipe{"f": {{Ref: "recipe:h", Fold: "its recipe is hidden"}, {Ref: "recipe:l"}}}
	rows := []portfolio.Row{{Ref: "recipe:h", Family: "f", Name: "H"}, {Ref: "recipe:l", Family: "f", Name: "L"}, {Ref: "p", Program: "s50-prog", Name: "Lane model"}}
	shown, folded := splitFolded(rows, live)
	if len(shown) != 1 || shown[0].Ref != "recipe:l" || len(folded) != 2 {
		t.Fatalf("shown %v folded %v", shown, folded)
	}
	if foldReason(&folded[0], live) == "" || foldReason(&folded[1], live) == "" {
		t.Fatal("a folded row says why")
	}
}

func TestARuleNamesItsColumnsInWords(t *testing.T) {
	if got := ruleName("The label rate by pu_location_id in the train window"); got != "the simple rule (the label rate by pu location id in the train window)" {
		t.Fatalf("%q", got)
	}
	if ruleName("") != "the simple rule" {
		t.Fatal("empty rule")
	}
}

func TestANewerRefusedVersionFillsWhatTheLiveJudgeDidNotRecordAndSaysSo(t *testing.T) {
	var j judged
	j.Data.Kind = "classify"
	j.Data.Metrics = map[string]json.RawMessage{
		"auc": json.RawMessage(`0.79`), "rule_auc": json.RawMessage(`0.72`),
		"curves": json.RawMessage(`[{"share":0.1,"recall":0.3,"ruleRecall":0.2}]`),
		"groups": json.RawMessage(`[{"rows":10,"chance":0.1,"observed":0.1},{"rows":10,"chance":0.9,"observed":0.8}]`),
	}
	v := &gen.ModelView{Ref: "recipe:r", ForWhom: optionalText("buyers"), Verdict: &gen.ModelViewVerdict{Measure: optionalText("pairs")}}
	absent := map[string]string{"chart": "none", "examples": "none"}
	(&Server{}).fillFromNewer(v, []versionJudged{{version: 5, j: j}}, 2, absent)
	if v.Chart == nil || !strings.Contains(*v.Chart.Source, "version 5, the newest trained (refused); the live version 2 recorded none") {
		t.Fatalf("%+v", v.Chart)
	}
	if v.Examples == nil || len(absent) != 0 {
		t.Fatalf("examples %+v absent %v", v.Examples, absent)
	}
}

func TestTheCardComesFirstAndALossStillShows(t *testing.T) {
	raw := `{"purpose":"classify","inputKind":"image","learner":"finetune","backend":"sagemaker",
		"verdict":{"state":"loses","text":"It does no better than the baseline.","model":0.61,"baseline":0.64,"higherIsBetter":true},
		"chart":{"kind":"gains","curve":[{"share":0.1,"recall":0.3}]},"drivers":[{"feature":"e_photo"}],"split":{"kind":"hash"},
		"lineage":{"tables":[{"dataset":"photos","version":4}]}}`
	var c modelCard
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	v := &gen.ModelView{Ref: "recipe:any", Title: optionalText("Any"), Verdict: &gen.ModelViewVerdict{State: ptrOf(gen.ModelViewVerdictStateBeats)}}
	absent := map[string]string{"chart": "none recorded", "drivers": "none recorded"}
	applyCard(v, &c, 3, absent)
	if *v.Verdict.State != gen.ModelViewVerdictStateLoses || *v.Chart.Kind != "gains" || *v.Chart.Source != "the card of version 3" {
		t.Fatalf("view %+v", v)
	}
	if *v.Lineage.Split != "hash" || len(absent) != 0 || len(*v.Drivers) != 1 {
		t.Fatalf("lineage %+v absent %v", v.Lineage, absent)
	}
	empty := &gen.ModelView{}
	why := map[string]string{}
	applyCard(empty, &modelCard{ModelView: gen.ModelView{Chart: &gen.ModelViewChart{Kind: optionalText("confusion")}}}, 3, why)
	if empty.Chart != nil || why["chart"] != "The confusion chart on the card of version 3 records no points behind it." {
		t.Fatalf("a card chart with no points behind it reached the page, absent %q", why["chart"])
	}
	row := &gen.ModelRow{Ref: "recipe:any", Name: "Any", Verdict: "Live model.", Health: gen.ModelHealthLine{State: "healthy"}}
	if hits := modelViewHits(row, v); len(hits) == 0 {
		t.Fatal("a card that loses read as fine on a row that does not say so")
	}
}

func TestEveryCardChartKindCarriesItsRecordedData(t *testing.T) {
	raw := `{"purpose":"classify","inputKind":"video","learner":"finetune","backend":"sagemaker","verdict":{"state":"beats"},
		"chart":{"kind":"confusion","confusion":{"labels":["walk","run"],"counts":[[40,2],[3,55]]}},
		"charts":[{"kind":"saliency","images":[{"key":"a.jpg","score":0.9,"thumbnail":"data:image/jpeg;base64,AA"}]},
			{"kind":"clip_frames","clips":[{"key":"c1","frames":[{"atSeconds":1.5,"weight":0.6}]}]},
			{"kind":"saliency"}],
		"candidates":[{"id":"c1","learner":"finetune","backend":"sagemaker","status":"won","passed":true}],
		"gate":[{"check":"gain over the rule","number":0.12,"bar":"at least 0.05","passed":true}],"cost":{"sagemakerUsd":1.25}}`
	var c modelCard
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	v := &gen.ModelView{Ref: "recipe:any"}
	absent := map[string]string{}
	applyCard(v, &c, 2, absent)
	applyCardMade(v, &c)
	if v.Chart == nil || (*v.Chart.Confusion.Counts)[1][1] != 55 || *v.Chart.Source != "the card of version 2" {
		t.Fatalf("chart %+v", v.Chart)
	}
	charts := *v.Charts
	if len(charts) != 2 || (*charts[0].Images)[0].Key != "a.jpg" || (*charts[1].Clips)[0].Frames[0].AtSeconds != 1.5 {
		t.Fatalf("charts %+v", charts)
	}
	if *v.Made.Learner != "finetune" || *v.Made.InputKind != "video" || len(*v.Candidates) != 1 || !*(*v.Gate)[0].Passed || *v.Cost.SagemakerUsd != 1.25 {
		t.Fatalf("made %+v", v.Made)
	}
	fillAbsent(v, absent)
	got := map[string]string{}
	for _, a := range *v.Absent {
		got[*a.Block] = *a.Reason
	}
	if got["charts"] != "The saliency chart on the card of version 2 records no points behind it." {
		t.Fatalf("absent %v", got)
	}
}

func TestAChartIsCheckedForItsRecordedPointsWhateverItsKind(t *testing.T) {
	row := &gen.ModelRow{Ref: "m@f", Name: "M", Verdict: "x"}
	counts := [][]int64{{4, 1}, {0, 5}}
	full := &gen.ModelView{Ref: "m@f", Title: optionalText("M"), Verdict: &gen.ModelViewVerdict{State: ptrOf(gen.ModelViewVerdictStateNoBaseline), Text: optionalText("No baseline: why.")},
		Chart: &gen.ModelViewChart{Kind: optionalText("confusion")}}
	full.Chart.Confusion = &struct {
		Counts *[][]int64 `json:"counts,omitempty"`
		Labels *[]string  `json:"labels,omitempty"`
	}{Counts: &counts}
	if hits := modelViewHits(row, full); len(hits) != 0 {
		t.Fatalf("a confusion chart with counts was flagged: %q", hits)
	}
	full.Chart.Confusion = nil
	if hits := modelViewHits(row, full); len(hits) != 1 || !strings.Contains(hits[0], "draws a confusion chart with no recorded points") {
		t.Fatalf("a confusion chart with no counts: %q", hits)
	}
	for _, ch := range []gen.ModelViewChart{{Images: &[]gen.ModelViewShot{{Key: "a"}}}, {Clips: &[]gen.ModelViewClip{{Key: "c"}}}} {
		if chartPoints(&ch) != 1 {
			t.Fatalf("chart %+v counts no points", ch)
		}
	}
}

func TestTheChampionsRecordFillsItsLineage(t *testing.T) {
	v := &gen.ModelView{Lineage: &gen.ModelViewLineage{Tables: &[]gen.ModelViewTable{{Dataset: optionalText("t1")}, {Dataset: optionalText("other")}}}}
	m := mr.Model{Version: 2, Made: mr.Made{DataVersion: 5, SnapshotID: "snap-1", CodeVersion: "abc", Split: "time"}}
	addMadeLineage(v, mr.Recipe{Table: "t1"}, &m)
	tables := *v.Lineage.Tables
	if len(tables) != 2 || *tables[0].Version != 5 || *tables[0].Snapshot != "snap-1" || *tables[1].Dataset != "other" {
		t.Fatalf("tables %+v", tables)
	}
	if *v.Lineage.Code != "abc" || *v.Lineage.Split != "time" || v.Lineage.Job != nil {
		t.Fatalf("lineage %+v", v.Lineage)
	}
	old := &gen.ModelView{}
	addMadeLineage(old, mr.Recipe{Table: "t1"}, &mr.Model{Version: 1})
	if old.Lineage != nil {
		t.Fatal("a version made before milestone 51 drew a lineage from nothing")
	}
}

func TestWithNoChampionPointerOnlyTheNewestChampionIsLive(t *testing.T) {
	if n := newestChampion([]registry.Version{{Version: 2, Status: "champion"}, {Version: 1, Status: "champion"}, {Version: 3, Status: "rejected"}}); n != 2 {
		t.Fatalf("%d", n)
	}
}

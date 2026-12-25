package api

import (
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func failedTrainRun(at time.Time, err string) gen.RecipeRun {
	passed := gen.RecipeBlockState{Block: mr.BlockData, State: mr.RunPassed}
	return gen.RecipeRun{RunId: "r-1", Flow: mr.FlowTrain, Mode: "full", State: mr.RunFailed, StartedAt: &at, Error: &err, Blocks: []gen.RecipeBlockState{passed}}
}

func TestANewestFailedLearnRunLeadsTheStateLineOnAnyEngine(t *testing.T) {
	at := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	runs := []gen.RecipeRun{failedTrainRun(at, "The train window has 248 positives and 2,748 negatives; it needs 500 of each")}
	why, failed := newestLearnFailure(runs)
	if !failed || why != "the train window has 248 positives and 2,748 negatives; it needs 500 of each." {
		t.Fatalf("got %q %v", why, failed)
	}
	r := mr.Recipe{RecipeID: "segments-x", Purpose: mr.PurposeSegment, Blocks: map[string]mr.Block{}}
	state := stateWords(r, &gen.RecipeLive{RecipeVersion: 1}, runs, modelFacts{outcome: "segments@x", learned: true})
	if !strings.HasPrefix(state, "Live, but its newest learn run failed: the train window has 248") {
		t.Fatalf("state %q", state)
	}
	older := failedTrainRun(at.Add(-time.Hour), "old")
	ok := gen.RecipeRun{RunId: "r-2", Flow: mr.FlowTrain, Mode: "full", State: mr.RunPassed, StartedAt: &at}
	if _, failed := newestLearnFailure([]gen.RecipeRun{older, ok}); failed {
		t.Fatal("an older failure under a newer pass still leads")
	}
}

func TestAPageThatHidesAFailedLearnRunIsAHit(t *testing.T) {
	at := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	state := "Live: version 1, with the model CEAP learned for this data."
	out := &gen.RecipeDetail{Live: &gen.RecipeLive{RecipeVersion: 1}, State: &state, Runs: []gen.RecipeRun{failedTrainRun(at, "this data has no entity profiles to group")}}
	hits := recipePageHits(out, "subscribers")
	if !strings.Contains(strings.Join(hits, "|"), "newest learn run failed (this data has no entity profiles to group)") {
		t.Fatalf("hits %v", hits)
	}
}

func TestALineThatSendsTheReaderToTheLogsWithNoLogLinkIsAHit(t *testing.T) {
	line := "No candidate passed. xgboost on sagemaker: (details in the logs)."
	p := &pageHits{seen: map[string]bool{}}
	p.line("state line", &line)
	if len(p.hits) != 1 || !strings.Contains(p.hits[0], "links no log") {
		t.Fatalf("hits %v", p.hits)
	}
}

func TestAModelsRowNamesTheModelItsNumbersComeFrom(t *testing.T) {
	for _, c := range []struct {
		verdict string
		want    bool
	}{
		{"It ranks 86 of 100 pairs the right way round. These numbers are from model 1, the model CEAP learned on its own for this data.", true},
		{"Live model: AUC 0.82. Live: version 1, model 3.", true},
		{"Not live: its flows trained model version 5 and no one has accepted a model of this recipe yet.", true},
		{"It ranks 86 of 100 pairs the right way round; the simple rule ranks 79.", false},
	} {
		if got := namesSource(c.verdict); got != c.want {
			t.Errorf("namesSource(%q) = %v", c.verdict, got)
		}
	}
	v := 1
	row := gen.ModelRow{Ref: "repurchase@olist_orders", Version: &v}
	if s := learnedSource(&row); !strings.Contains(s, "model 1") {
		t.Fatalf("source %q", s)
	}
}

func TestARunSourceNamesTheModelAndTheDay(t *testing.T) {
	at := time.Date(2026, 12, 25, 17, 0, 0, 0, time.UTC)
	v := 5
	if got := runSource(&gen.RecipeRun{ModelVersion: &v, StartedAt: &at}); got != " (model 5, learned on 25 December 2026)" {
		t.Fatalf("got %q", got)
	}
	if runSource(nil) != "" {
		t.Fatal("nil run")
	}
}

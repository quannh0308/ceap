package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

type endedFlows map[string]mr.FlowInput

func (endedFlows) Running(context.Context, string, string) (bool, error) { return false, nil }

func (e endedFlows) Input(_ context.Context, arn string) (mr.FlowInput, error) { return e[arn], nil }

type apiRun struct {
	RunID, State, Error string
	EndedAt             *string
}

// endThreeRuns starts three train runs and ends their flows as the end rule reports an abort, a timeout and a flow
// failure outside the blocks, through the runner's own release.
func endThreeRuns(t *testing.T, g recipeRig, ends map[string]string) {
	t.Helper()
	ctx := context.Background()
	inputs := endedFlows{}
	for run := range ends {
		in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RunID: run, RecipeVersion: 1}
		if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
			t.Fatal(err)
		}
		inputs["arn:"+run] = in
	}
	r := runner.New(runner.Deps{Store: g.store, Running: inputs})
	for run, end := range ends {
		if _, err := r.Handle(ctx, runner.Request{Op: runner.OpRelease, Execution: run, ExecutionArn: "arn:" + run, End: end}); err != nil {
			t.Fatal(err)
		}
	}
}

func readRuns(t *testing.T, g recipeRig) map[string]apiRun {
	t.Helper()
	code, body := serve(t, g.s.deps, http.MethodGet, "/families/shop_orders/recipes/shop-repeat", "")
	if code != http.StatusOK {
		t.Fatalf("%d %v", code, body)
	}
	raw, _ := json.Marshal(body["runs"])
	var runs []apiRun
	if err := json.Unmarshal(raw, &runs); err != nil {
		t.Fatal(err)
	}
	out := map[string]apiRun{}
	for _, r := range runs {
		out[r.RunID] = r
	}
	return out
}

func TestARunWhoseFlowEndedWithoutItsFinishReadsCEAPsStopWordsAndItsEndThroughTheAPI(t *testing.T) {
	g := newRecipeRig()
	g.create(t)
	endThreeRuns(t, g, map[string]string{"r-aborted": "ABORTED", "r-timed": "TIMED_OUT", "r-flowfail": "FAILED"})
	runs := readRuns(t, g)
	for id, w := range map[string][2]string{
		"r-aborted":  {"stopped", "This run was stopped before it finished. The blocks after the last one shown did not run."},
		"r-timed":    {"stopped", "This run passed the time limit of a recipe flow and was stopped."},
		"r-flowfail": {"failed", "This run's flow failed outside its blocks and recorded no reason."},
	} {
		run, ok := runs[id]
		if !ok || run.State != w[0] || !strings.HasPrefix(run.Error, w[1]) || strings.Contains(run.Error, "did not expect") {
			t.Errorf("%s reads %q %q, want %q %q", id, run.State, run.Error, w[0], w[1])
		}
		if run.EndedAt == nil || *run.EndedAt == "" {
			t.Errorf("%s has no endedAt", id)
		}
	}
}

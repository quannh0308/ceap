package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memActionDetails struct {
	action    store.Action
	result    *store.Result
	resultErr error
}

func (m memActionDetails) GetAction(_ context.Context, runID, actionID string) (store.Action, error) {
	if actionID != m.action.ActionID {
		return store.Action{}, fmt.Errorf("no action %s in run %s: %w", actionID, runID, store.ErrActionNotFound)
	}
	return m.action, nil
}

func (m memActionDetails) GetResult(context.Context, string, string) (store.Result, bool, error) {
	if m.result == nil {
		return store.Result{}, false, m.resultErr
	}
	return *m.result, true, nil
}

func actionDetailDeps(field string, pii bool, result *store.Result) Deps {
	ds := confirmedDatasets()
	if pii {
		ds.latest.Schema.PIIColumns = []string{field}
	}
	return Deps{
		Datasets: ds,
		Programs: &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1, SpecYAML: specYAML, GapsSQL: gapsSQL}}},
		ActionDetails: memActionDetails{result: result, action: store.Action{
			RunID: testRunID, ActionID: "a1", ProgramID: "catalog-fill", Kind: "ask", Status: store.StatusDeferred, Field: field,
			Reason: "asks_per_person_per_day", PSuccess: 0.2, Cost: 0.3, EV: -0.1,
			Considered: []chooser.Option{{Kind: "auto_fill", Reason: "no_candidates"}, {Kind: "ask", Available: true, PSuccess: 0.2, Cost: 0.3, EV: -0.1}},
		}},
	}
}

func answered() *store.Result {
	return &store.Result{Kind: "ask", Source: "person", Answer: "red mug", CapturedAt: time.Date(2026, 12, 9, 11, 2, 0, 0, time.UTC)}
}

func TestGetRunActionExplainsTheChoice(t *testing.T) {
	code, body := serve(t, actionDetailDeps("description", false, answered()), http.MethodGet, "/runs/"+testRunID+"/actions/a1", "")
	if code != http.StatusOK || body["arm"] != "treated" || body["kind"] != "ask" {
		t.Fatalf("%d %v", code, body)
	}
	budget, _ := body["budget"].(map[string]any)
	considered, _ := body["considered"].([]any)
	result, _ := body["result"].(map[string]any)
	first, _ := considered[0].(map[string]any)
	if budget["decision"] != "deferred" || len(considered) != 2 || first["ev"] != nil || first["reason"] != "no_candidates" {
		t.Fatalf("body = %v", body)
	}
	if result["answer"] != "red mug" || result["capturedAt"] != "2026-12-09T11:02:00Z" || result["source"] != "person" {
		t.Fatalf("result = %v", result)
	}
}

func TestGetRunActionHidesAnswersOfPIIFields(t *testing.T) {
	code, body := serve(t, actionDetailDeps("email", true, answered()), http.MethodGet, "/runs/"+testRunID+"/actions/a1", "")
	result, _ := body["result"].(map[string]any)
	if code != http.StatusOK || result["kind"] != "ask" || result["answer"] != nil {
		t.Fatalf("%d %v", code, body)
	}
	deps := actionDetailDeps("description", false, nil)
	code, body = serve(t, deps, http.MethodGet, "/runs/"+testRunID+"/actions/a1", "")
	if code != http.StatusOK || body["result"] != nil {
		t.Fatalf("%d %v", code, body)
	}
}

func TestGetRunActionErrors(t *testing.T) {
	code, body := serve(t, actionDetailDeps("description", false, nil), http.MethodGet, "/runs/"+testRunID+"/actions/nope", "")
	if code != http.StatusNotFound || body["code"] != "action_not_found" {
		t.Fatalf("%d %v", code, body)
	}
	broken := actionDetailDeps("description", false, nil)
	broken.ActionDetails = memActionDetails{action: store.Action{ActionID: "a1"}, resultErr: errors.New("down")}
	if code, _ := serve(t, broken, http.MethodGet, "/runs/"+testRunID+"/actions/a1", ""); code != http.StatusInternalServerError {
		t.Fatalf("result error: %d", code)
	}
	noProgram := actionDetailDeps("description", false, answered())
	noProgram.Programs = &memPrograms{}
	if code, _ := serve(t, noProgram, http.MethodGet, "/runs/"+testRunID+"/actions/a1", ""); code != http.StatusNotFound {
		t.Fatalf("missing program: %d", code)
	}
}

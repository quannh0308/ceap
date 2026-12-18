package api

import (
	"context"
	"encoding/json"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type recordingBrain struct {
	plans  []brain.Plan
	runs   []brain.LearnRun
	scores []brain.LearnRun
}

func (r *recordingBrain) StartLearn(_ context.Context, run brain.LearnRun) error {
	r.runs = append(r.runs, run)
	if run.Kind == brain.KindShop {
		var p brain.Plan
		if err := json.Unmarshal(run.Plan, &p); err != nil {
			return err
		}
		r.plans = append(r.plans, p)
	}
	return nil
}

func (r *recordingBrain) StartScore(_ context.Context, run brain.LearnRun) error {
	r.scores = append(r.scores, run)
	return nil
}

func newBrainFixture() (homeFixture, *recordingBrain) {
	h := newHomeFixture()
	jobs := &recordingBrain{}
	h.deps.Home.Learn, h.deps.Home.BrainJob = jobs, "ceap-dev-brain"
	return h, jobs
}

func models(body map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, m := range body["models"].([]any) {
		mm := m.(map[string]any)
		out[mm["name"].(string)] = mm
	}
	return out
}

func TestGetDataBrainBeforeLearning(t *testing.T) {
	h, _ := newBrainFixture()
	code, body := serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/brain", "")
	if code != http.StatusOK || body["state"] != "not_set_up" || models(body)[brain.LowScore]["outcomeNoun"] != "bad reviews" {
		t.Fatalf("code %d body %v", code, body)
	}
	m := models(body)
	if m[brain.LowScore]["state"] != "no_labels" || m[brain.LowScore]["reason"] != "needs a review date" {
		t.Fatalf("low score %v", m[brain.LowScore])
	}
	if m[brain.Repurchase]["reason"] != "not learned yet" || len(body["loop"].([]any)) != 5 {
		t.Fatalf("repurchase %v loop %v", m[brain.Repurchase], body["loop"])
	}
}

func TestStartBrainLearningThenReadTheChampion(t *testing.T) {
	h, jobs := newBrainFixture()
	h.storeRollup(t)
	code, body := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/brain/learn", "")
	if code != http.StatusOK || body["state"] != "learning" || len(jobs.plans) != 1 {
		t.Fatalf("code %d body %v plans %d", code, body, len(jobs.plans))
	}
	if models(body)[brain.Repurchase]["state"] != "training" {
		t.Fatalf("models %v", body["models"])
	}
	auc := 0.71
	ready := brain.State{Status: brain.StateReady, Versions: jobs.plans[0].Versions(), LearnedAt: "2026-12-15T10:00:00Z",
		Models: []brain.Model{{Name: brain.Repurchase, State: "champion", Version: 2, TrainedAt: "2026-12-15T10:00:00Z", Examples: 900, Positives: 40,
			AUC: &auc, Drivers: []brain.Driver{{Feature: "past_orders", Label: "Buyer's earlier orders", Weight: 0.4, Direction: "up"}}}}}
	raw, _ := json.Marshal(ready)
	h.blobs.items[brain.Key("shop_orders")+"/"+brain.LatestSK] = raw
	code, body = serve(t, h.deps, http.MethodGet, "/datasets/shop_orders/brain", "")
	m := models(body)[brain.Repurchase]
	if code != http.StatusOK || body["state"] != "ready" || m["state"] != "champion" || m["auc"] != 0.71 || len(m["drivers"].([]any)) != 1 {
		t.Fatalf("code %d body %v", code, body)
	}
	loop := body["loop"].([]any)
	if loop[0].(map[string]any)["state"] != "done" || loop[4].(map[string]any)["state"] != "done" {
		t.Fatalf("loop %v", loop)
	}
}

func TestRefreshHomeAndWeeklyLearn(t *testing.T) {
	h, jobs := newBrainFixture()
	srv := NewServer(config.Config{}, h.deps)
	if err := srv.RefreshHome(context.Background(), "shop_orders", ""); err != nil || len(jobs.plans) != 1 {
		t.Fatalf("refresh: %d %v", len(jobs.plans), err)
	}
	if err := srv.LearnBrains(context.Background()); err != nil || len(jobs.plans) != 2 {
		t.Fatalf("weekly: %d %v", len(jobs.plans), err)
	}
	h.blobs.items[brain.IndexPK+"/"+brain.IndexSK] = []byte(`["shop_orders","gone"]`)
	if err := srv.LearnBrains(context.Background()); err != nil || len(jobs.plans) != 3 {
		t.Fatalf("weekly skips unknown families: %d %v", len(jobs.plans), err)
	}
	h.deps.Home.Learn = nil
	if err := NewServer(config.Config{}, h.deps).LearnBrains(context.Background()); err != nil {
		t.Fatal(err)
	}
	if code, _ := serve(t, h.deps, http.MethodPost, "/datasets/shop_orders/brain/learn", ""); code < 400 {
		t.Fatalf("no brain job must fail, got %d", code)
	}
}

func TestConvertActionCarriesValueChanceAndDrivers(t *testing.T) {
	ev, chance := 12.5, 0.4
	a := home.Action{ID: home.ActionWatchLate, Kind: home.KindCheck, ExpectedValue: &ev, Chance: &chance, Model: "low-score-risk@2", OutcomeUnit: "bad reviews caught",
		Drivers: []home.PredictionDriver{{Feature: "days_late", Label: "Days late", Weight: 0.3, Direction: "up"}}}
	got := convertAction(a)
	if *got.ExpectedValue != ev || *got.Chance != chance || *got.Model != a.Model || *got.OutcomeUnit != a.OutcomeUnit || len(*got.Drivers) != 1 || *(*got.Drivers)[0].Direction != "up" {
		t.Fatalf("action %+v", got)
	}
	if plain := convertAction(home.Action{ID: "x"}); plain.Drivers != nil || plain.Model != nil {
		t.Fatalf("plain %+v", plain)
	}
}

func TestFillModelCarriesTheRuleBands(t *testing.T) {
	var m gen.LearnedModel
	fillModel(&m, &brain.Model{Name: brain.ReviewText, State: "rejected", Decider: brain.DeciderRule, RuleExamples: 80, Scores: &brain.Scores{Table: "t"},
		Bands: []brain.Band{{Label: "0 earlier written reviews", Examples: 80, Rate: 0.4}}})
	if *m.Decider != "rule" || *m.RuleExamples != 80 || len(*m.Bands) != 1 || (*m.Bands)[0].Rate != 0.4 {
		t.Fatalf("model %+v", m)
	}
}

func TestFillModelCarriesRecipeAndTrust(t *testing.T) {
	var m gen.LearnedModel
	fillModel(&m, &brain.Model{Name: brain.ReviewText, State: "failed_checks",
		Recipe: json.RawMessage(`{"path":"brain","label":{"thresholds":{"LOW_SCORE":2},"horizonDays":180}}`),
		Trust:  json.RawMessage(`{"calibrationMethod":"platt","reliability":[{"predicted":0.1,"observed":0.12,"examples":50}]}`)})
	if (*m.Recipe.Label.Thresholds)["LOW_SCORE"] != 2 || *m.Recipe.Label.HorizonDays != 180 {
		t.Fatalf("recipe %+v", m.Recipe)
	}
	if *m.Trust.CalibrationMethod != "platt" || (*m.Trust.Reliability)[0].Examples != 50 {
		t.Fatalf("trust %+v", m.Trust)
	}
	var old gen.LearnedModel
	fillModel(&old, &brain.Model{Name: brain.ReviewText, State: "champion"})
	if old.Recipe != nil || old.Trust != nil {
		t.Fatalf("old model %+v", old)
	}
}

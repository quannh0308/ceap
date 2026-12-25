package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func (m *memBlobs) CreateBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) (bool, error) {
	if _, ok, _ := m.GetBlob(ctx, pk, sk); ok {
		return false, nil
	}
	return true, m.PutBlob(ctx, pk, sk, body, at)
}

func newLabelFixture(t *testing.T) (Deps, *memBlobs, *recordingBrain) {
	t.Helper()
	deps, _ := newPaysimFixture()
	cat := deps.Datasets.(shopCatalog)
	d := cat.sets["paysim"]
	d.Schema.TimeColumn = "step"
	cat.sets["paysim"] = d
	q := deps.Questions.(*memQuestions)
	st := q.items["paysim"]
	st.Result.Labels = []business.Label{{Dataset: "paysim", Column: "isFraud", Positive: "1", Positives: 1000, Rows: 5000, Rule: "isFlaggedFraud"}}
	q.items["paysim"] = st
	blobs, jobs := &memBlobs{items: map[string][]byte{}}, &recordingBrain{}
	deps.DatasetVersions, deps.Profiles, deps.Datasets = cat, cat, cat
	deps.Home = HomeDeps{Blobs: blobs, Learn: jobs, BrainJob: "ceap-dev-brain"}
	return deps, blobs, jobs
}

func labelModel(t *testing.T, body map[string]any) map[string]any {
	t.Helper()
	m, ok := models(body)["label-paysim-isFraud"]
	if !ok {
		t.Fatalf("no label model in %v", body["models"])
	}
	return m
}

func TestAPassedFirstModelShowsItsNumbersAndAcceptMakesItTheChampion(t *testing.T) {
	deps, blobs, jobs := newLabelFixture(t)
	_, body := serve(t, deps, http.MethodGet, "/datasets/paysim/brain", "")
	if m := labelModel(t, body); m["state"] != "suggested" || m["card"] != nil {
		t.Fatalf("before any run %v", m)
	}
	card, _ := json.Marshal(brain.OutcomeCard{State: "passed", Mode: brain.ModeFirst, Counts: map[string]map[string]int{
		"train": {"positives": 34, "negatives": 2966}, "calibration": {"positives": 11, "negatives": 989}, "test": {"positives": 12, "negatives": 988}},
		Cuts: []float64{1_500_000_000, 1_550_000_000}, Rule: "the source's own rule flag isFlaggedFraud", TestRows: 1000,
		Judge: map[string]any{"pr_auc": 0.41, "rule_pr_auc": 0.02, "pr_auc_low": 0.2, "recall_at_budget": 0.25, "rare": true, "passed": true, "failed": []any{}},
		Model: json.RawMessage(`{"modelUri":"s3://b/models/label-paysim-isFraud/first-1/trees.json","run":"r1"}`)})
	blobs.items[brain.Key("paysim")+"/"+brain.FirstKey("label-paysim-isFraud", 1)] = card
	_, body = serve(t, deps, http.MethodGet, "/datasets/paysim/brain", "")
	m := labelModel(t, body)
	c := m["card"].(map[string]any)
	if m["state"] != "suggested" || c["prAuc"] != 0.41 || c["rulePrAuc"] != 0.02 || c["accepted"] != false || len(c["windows"].([]any)) != 3 || c["acceptBlocked"] != nil {
		t.Fatalf("first model card %v", m)
	}
	code, got := serve(t, deps, http.MethodPost, "/datasets/paysim/actions/learn-paysim-isFraud/start", "{}")
	if code != http.StatusOK || got["state"] != "running" || len(jobs.runs) != 0 || len(jobs.scores) != 1 {
		t.Fatalf("accept %d %v learn %d score %d", code, got, len(jobs.runs), len(jobs.scores))
	}
	_, body = serve(t, deps, http.MethodGet, "/datasets/paysim/brain", "")
	if m := labelModel(t, body); m["state"] != "champion" || m["card"].(map[string]any)["accepted"] != true {
		t.Fatalf("after accept %v", m)
	}
}

func TestAcceptWithNoFirstModelStartsTheGatedRunAndASpecLearnsByName(t *testing.T) {
	deps, _, jobs := newLabelFixture(t)
	code, _ := serve(t, deps, http.MethodPost, "/datasets/paysim/actions/learn-paysim-isFraud/start", "{}")
	if code != http.StatusOK || len(jobs.runs) != 1 || jobs.runs[0].Mode != brain.ModeFull || jobs.runs[0].Name != "label-paysim-isFraud" {
		t.Fatalf("accept %d runs %+v", code, jobs.runs)
	}
	var spec brain.Spec
	if err := json.Unmarshal(jobs.runs[0].Spec, &spec); err != nil || spec.Rule.Kind != brain.RuleFlag || spec.Label.Condition != "isFraud = 1" {
		t.Fatalf("spec %+v %v", spec, err)
	}
	code, body := serve(t, deps, http.MethodPost, "/datasets/paysim/brain/learn", `{"name":"large-transfer","table":"paysim","condition":"amount > 100000","population":"type = 'TRANSFER'","leakage":["amount"]}`)
	if code != http.StatusOK || len(jobs.runs) != 2 || jobs.runs[1].Name != "large-transfer" {
		t.Fatalf("spec learn %d runs %d %v", code, len(jobs.runs), body)
	}
	if _, ok := models(body)["large-transfer"]; !ok {
		t.Fatalf("models %v", body["models"])
	}
	code, body = serve(t, deps, http.MethodPost, "/datasets/paysim/brain/learn", `{"name":"bad","table":"paysim","condition":"nope = 1"}`)
	if code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body), "not a column") {
		t.Fatalf("bad spec %d %v", code, body)
	}
}

func TestATableWithNoTimeColumnIsRefusedWithItsReason(t *testing.T) {
	deps, _, _ := newLabelFixture(t)
	cat := deps.Datasets.(shopCatalog)
	d := cat.sets["paysim"]
	d.Schema.TimeColumn = ""
	cat.sets["paysim"] = d
	deps.Datasets = cat
	code, body := serve(t, deps, http.MethodPost, "/datasets/paysim/actions/learn-paysim-isFraud/start", "{}")
	if code != http.StatusBadRequest || !strings.Contains(fmt.Sprint(body), "no time column") {
		t.Fatalf("no time %d %v", code, body)
	}
}

func TestARefusedPackOutcomeShowsItsCounts(t *testing.T) {
	deps, _, _ := newLabelFixture(t)
	_, body := serve(t, deps, http.MethodGet, "/datasets/paysim/brain", "")
	m := models(body)["dormant-account"]
	if m["state"] != "refused" || !strings.Contains(m["reason"].(string), "Counts: 5,000") || m["examples"] != 5000.0 {
		t.Fatalf("refused %v", m)
	}
}

func TestWithAutoTrainOffASettledVersionOnlyCountsItsWindows(t *testing.T) {
	deps, _, jobs := newLabelFixture(t)
	q := deps.Questions.(*memQuestions)
	st := q.items["paysim"]
	st.Result.Labels[0].Positives = 900
	q.items["paysim"] = st
	srv := NewServer(config.Config{}, deps)
	if err := srv.startFirstModels(context.Background(), mustFamily(t, srv, "paysim")); err != nil {
		t.Fatal(err)
	}
	if len(jobs.runs) != 1 || jobs.runs[0].Mode != brain.ModeFirst || jobs.runs[0].CapUSD != brain.FirstCapUSD {
		t.Fatalf("auto-train is on by default: %+v", jobs.runs)
	}
}

func mustFamily(t *testing.T, s *Server, id string) home.Family {
	t.Helper()
	f, _, err := s.loadFamily(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestADerivedLabelCountsItsWindowsAndAChampionAppShowsItsOwnDrivers(t *testing.T) {
	spec := json.RawMessage(`{"name":"tip","label":{"kind":"column","table":"nyc","condition":"tip_amount >= 0.2 * fare_amount"},"population":"payment_type = 1"}`)
	latest := &brain.OutcomeCard{State: "passed", Mode: brain.ModeFull, Counts: map[string]map[string]int{
		"train": {"positives": 200, "negatives": 115}, "test": {"positives": 76, "negatives": 28}},
		Drivers: []brain.Driver{{Feature: "r_fare_amount", Label: "fare_amount", Weight: 0.6}, {Feature: "r_extra", Label: "extra", Weight: 0.2}}}
	st := brain.OutcomeState{Spec: spec, Latest: latest}
	c, app := championCard(st, latest)
	out := convertCard(c, "tip")
	markLabelDrivers(&out, spec)
	if app != "" || (*out.Drivers)[0].FromLabel == nil || !*(*out.Drivers)[0].FromLabel || (*out.Drivers)[1].FromLabel != nil {
		t.Fatalf("label drivers %+v app %q", *out.Drivers, app)
	}
	if p, n := countWindows(&out); p != 276 || n != 419 {
		t.Fatalf("a derived label counts its windows: %d of %d", p, n)
	}
	st.Champion = json.RawMessage(`{"run":"r2","drivers":[{"feature":"r_balance_error","label":"balance_error","weight":0.9}],"judge":{"pr_auc":0.994},"stage":{"stage":"features","app":"features-sql"}}`)
	c, app = championCard(st, latest)
	out = convertCard(c, "tip")
	if app != "features-sql" || (*out.Drivers)[0].Feature != "r_balance_error" || *out.PrAuc != 0.994 || latest.Drivers[0].Feature != "r_fare_amount" {
		t.Fatalf("champion card %+v app %q", out, app)
	}
}

func TestAChampionOutcomeMovesTheLearningLoop(t *testing.T) {
	loop := buildLoop(home.Rollup{}, brain.State{}, nil)
	trained, scored, v := time.Date(2026, 12, 18, 1, 0, 0, 0, time.UTC), time.Date(2026, 12, 18, 2, 0, 0, 0, time.UTC), 2
	models := []gen.LearnedModel{{State: "suggested", Card: &gen.OutcomeCard{}},
		{State: "champion", Card: &gen.OutcomeCard{TrainedAt: &trained, Scores: &gen.OutcomeScores{ScoredAt: &scored, DataVersion: &v}}}}
	markOutcomeModels(loop, models)
	if loop[1].State != "done" || !loop[1].At.Equal(trained) || loop[2].State != "done" || loop[3].State != "waiting" {
		t.Fatalf("predict and rank: %+v", loop)
	}
	if loop[4].State != "done" || !loop[4].At.Equal(scored) || !strings.Contains(*loop[4].Note, "version 2") {
		t.Fatalf("learn again: %+v", loop[4])
	}
}

package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type fakeRegistry map[string][]registry.Version

func (f fakeRegistry) GetChampion(_ context.Context, name string) (registry.Version, bool, error) {
	for i := range f[name] {
		if f[name][i].Status == registry.StatusChampion {
			return f[name][i], true, nil
		}
	}
	return registry.Version{}, false, nil
}

func (f fakeRegistry) ListVersions(_ context.Context, name string, _ int) ([]registry.Version, error) {
	return f[name], nil
}

type fakeTrainer struct{ busy bool }

func (f fakeTrainer) StartTraining(_ context.Context, name string, target registry.Target) (string, error) {
	if f.busy {
		return "", registry.ErrTrainingInProgress
	}
	return "exec-" + name + "-" + target.Program + "-" + target.Dataset, nil
}

func serveModel(t *testing.T, method, path string, busy bool) (status int, body map[string]any) {
	t.Helper()
	reg := fakeRegistry{"response-propensity": {
		{Version: 2, Program: "review-request", Status: registry.StatusRejected, Metrics: registry.Metrics{K: 20, GainAtBudget: 0.004}},
		{Version: 1, Program: "review-request", Status: registry.StatusChampion, Metrics: registry.Metrics{K: 20, GainAtBudget: 0.15}},
	}}
	catalog := &fakeCatalog{programs: []program.Version{
		{ID: "fraud-check", SpecYAML: "program: fraud-check\ndataset: paysim\nrank:\n  model: fraud-score\n"},
		{ID: "review-request", SpecYAML: "program: review-request\ndataset: olist\nrank:\n  model: response-propensity\n"},
	}}
	deps := Deps{Models: ModelDeps{Registry: reg, Trainer: fakeTrainer{busy: busy}}, Catalog: catalog}
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{}, deps).ServeHTTP(rec, httptest.NewRequest(method, path, http.NoBody))
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return rec.Code, body
}

func TestModelRoutes(t *testing.T) {
	cases := []struct {
		name, method, path string
		busy               bool
		wantStatus         int
		wantKey, wantValue string
	}{
		{"get", http.MethodGet, "/models/response-propensity", false, http.StatusOK, "program", "review-request"},
		{"get unknown", http.MethodGet, "/models/ghost", false, http.StatusNotFound, "code", "model_not_found"},
		{"train", http.MethodPost, "/models/response-propensity/train", false, http.StatusAccepted, "executionId", "exec-response-propensity-review-request-olist"},
		{"train first time", http.MethodPost, "/models/fraud-score/train", false, http.StatusAccepted, "executionId", "exec-fraud-score-fraud-check-paysim"},
		{"train unknown", http.MethodPost, "/models/ghost/train", false, http.StatusNotFound, "code", "model_not_found"},
		{"train busy", http.MethodPost, "/models/response-propensity/train", true, http.StatusConflict, "code", "training_in_progress"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := serveModel(t, tc.method, tc.path, tc.busy)
			if status != tc.wantStatus || body[tc.wantKey] != tc.wantValue {
				t.Fatalf("status %d body %v", status, body)
			}
		})
	}
}

func TestGetModelReturnsTheChampionAndVersions(t *testing.T) {
	_, body := serveModel(t, http.MethodGet, "/models/response-propensity", false)
	champion, _ := body["champion"].(map[string]any)
	versions, _ := body["versions"].([]any)
	if champion["version"] != 1.0 || len(versions) != 2 {
		t.Fatalf("body %v", body)
	}
}

func TestReadChampionForTheReadout(t *testing.T) {
	reg := fakeRegistry{"response-propensity": {{Version: 4, Status: registry.StatusChampion, Metrics: registry.Metrics{GainAtBudget: 0.15}}}}
	s := NewServer(config.Config{}, Deps{Models: ModelDeps{Registry: reg}})
	ranked := program.Spec{Rank: &program.Rank{Model: "response-propensity"}}
	got, err := s.readChampion(context.Background(), ranked)
	if err != nil || got == nil || got.Version != 4 || got.OfflineGainAtBudget != 0.15 {
		t.Fatalf("champion %+v err %v", got, err)
	}
	if got, _ := s.readChampion(context.Background(), program.Spec{}); got != nil {
		t.Fatalf("champion %+v", got)
	}
	r := convertReadout(readout.Readout{Model: &readout.ModelSection{Version: 4, K: 20}})
	if r.Model == nil || r.Model.ChampionVersion != 4 || r.Model.K != 20 {
		t.Fatalf("model %+v", r.Model)
	}
}

func TestConvertReadoutCarriesTheTimeToFix(t *testing.T) {
	median := 5.5
	f := &readout.TimeToFix{Treated: readout.FixTime{Closed: 3, MedianHours: &median}, ByFix: 2, ByRoute: 1, Open: 4}
	r := convertReadout(readout.Readout{TimeToFix: f})
	if r.TimeToFix == nil || r.TimeToFix.Treated.Closed != 3 || *r.TimeToFix.Treated.MedianHours != 5.5 || r.TimeToFix.ClosedByFix != 2 || r.TimeToFix.Open != 4 {
		t.Fatalf("time to fix %+v", r.TimeToFix)
	}
	if r.TimeToFix.Holdout.P90Hours != nil {
		t.Fatalf("holdout %+v", r.TimeToFix.Holdout)
	}
	if convertReadout(readout.Readout{}).TimeToFix != nil {
		t.Fatal("no section without the metric")
	}
}

func TestConvertReadoutCarriesValueAndDelivery(t *testing.T) {
	r := convertReadout(readout.Readout{
		Value:    &readout.Value{Treated: readout.ValueArm{Subjects: 40, Mean: 12}, Holdout: readout.ValueArm{Subjects: 8, Mean: 10}, Diff: 2, CI95: [2]float64{0.5, 3.5}, WindowDays: 30},
		Delivery: &readout.Delivery{HandedOff: 51, Sent: 38, Pending: 7, ReceiptDays: 3},
	})
	if r.Value == nil || r.Value.Treated.Subjects != 40 || r.Value.Diff != 2 || r.Value.Ci95[1] != 3.5 || r.Value.WindowDays != 30 {
		t.Fatalf("value %+v", r.Value)
	}
	if r.Delivery == nil || r.Delivery.Sent != 38 || r.Delivery.Pending != 7 {
		t.Fatalf("delivery %+v", r.Delivery)
	}
	if empty := convertReadout(readout.Readout{}); empty.Value != nil || empty.Delivery != nil {
		t.Fatal("no sections without hand-offs")
	}
}

func TestConvertModelVersionCarriesRecipeAndTrust(t *testing.T) {
	v := registry.Version{Version: 3, Status: registry.StatusFailed, Reason: "failed checks: negatives",
		Recipe: `{"path":"sagemaker","seed":7,"split":{"test":{"rows":40}}}`,
		Trust:  `{"baseRate":0.987,"checks":[{"name":"negatives","passed":false,"detail":"3 in the test set"}],"intervals":{"auc":{"low":0.6,"high":0.7}}}`}
	got := convertModelVersion(&v)
	if *got.Reason != v.Reason || *got.Recipe.Path != "sagemaker" || *got.Recipe.Seed != 7 || got.Recipe.Split.Test.Rows != 40 {
		t.Fatalf("recipe %+v", got)
	}
	if *got.Trust.BaseRate != 0.987 || (*got.Trust.Checks)[0].Passed || got.Trust.Intervals.Auc.Low != 0.6 {
		t.Fatalf("trust %+v", got.Trust)
	}
	old := convertModelVersion(&registry.Version{Version: 1, Status: registry.StatusChampion, Recipe: "not json"})
	if old.Recipe != nil || old.Trust != nil || old.Reason != nil {
		t.Fatalf("an old version shows no recipe: %+v", old)
	}
}

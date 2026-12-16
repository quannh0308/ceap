package registry

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"strings"
	"testing"
)

const twoTreeModel = `{"learner": {
  "feature_names": ["a", "b"],
  "learner_model_param": {"base_score": "5E-1"},
  "gradient_booster": {"model": {"trees": [
    {"left_children": [1, -1, -1], "right_children": [2, -1, -1], "split_indices": [0, 0, 0],
     "split_conditions": [10.0, 1.0, -1.0], "default_left": [1, 0, 0]},
    {"left_children": [1, -1, -1], "right_children": [2, -1, -1], "split_indices": [1, 0, 0],
     "split_conditions": [0.5, 0.25, 0.5], "default_left": [0, 0, 0]}
  ]}}}}`

func sigmoid(x float64) float64 { return 1 / (1 + math.Exp(-x)) }

func TestPredictSumsLeavesAndAppliesTheLogistic(t *testing.T) {
	e, err := LoadEnsemble(strings.NewReader(twoTreeModel))
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		row    map[string]float64
		margin float64
	}{
		{"both left", map[string]float64{"a": 5, "b": 0}, 1.25},
		{"split value goes right", map[string]float64{"a": 10, "b": 1}, -0.5},
		{"missing a goes left", map[string]float64{"b": 1}, 1.5},
		{"missing b goes right", map[string]float64{"a": 20}, -0.5},
		{"nan is missing", map[string]float64{"a": math.NaN(), "b": math.NaN()}, 1.5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := e.Predict(tt.row); math.Abs(got-sigmoid(tt.margin)) > 1e-9 {
				t.Fatalf("Predict = %v, want %v", got, sigmoid(tt.margin))
			}
		})
	}
}

func TestLoadEnsembleRejectsBadModels(t *testing.T) {
	tests := []struct {
		name, text string
	}{
		{"not json", "{"},
		{"base score", strings.Replace(twoTreeModel, `"5E-1"`, `"1.5"`, 1)},
		{"no base score", strings.Replace(twoTreeModel, `"5E-1"`, `""`, 1)},
		{"short arrays", strings.Replace(twoTreeModel, `"default_left": [1, 0, 0]`, `"default_left": [1]`, 1)},
		{"child outside", strings.Replace(twoTreeModel, `"right_children": [2, -1, -1]`, `"right_children": [7, -1, -1]`, 1)},
		{"feature outside", strings.Replace(twoTreeModel, `"split_indices": [1, 0, 0]`, `"split_indices": [5, 0, 0]`, 1)},
		{"empty tree", strings.Replace(twoTreeModel, `"left_children": [1, -1, -1]`, `"left_children": []`, 1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := LoadEnsemble(strings.NewReader(tt.text)); err == nil {
				t.Fatal("want an error")
			} else if tt.name != "not json" && !errors.Is(err, ErrBadEnsemble) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

type golden struct {
	Features []string    `json:"features"`
	Rows     [][]float64 `json:"rows"`
}

func TestPredictMatchesThePythonScoresOnThePaySimFixture(t *testing.T) {
	f, err := os.Open("../../../../fixtures/fraud_model.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	e, err := LoadEnsemble(f)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../../../../fixtures/fraud_scores.json")
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.Unmarshal(data, &g); err != nil || len(g.Rows) != 5000 {
		t.Fatalf("golden rows %d, err %v", len(g.Rows), err)
	}
	for i, r := range g.Rows {
		row := map[string]float64{}
		for j, name := range g.Features {
			row[name] = r[j]
		}
		if got, want := e.Predict(row), r[len(r)-1]; math.Abs(got-want) > 1e-6 {
			t.Fatalf("row %d: Go %v, Python %v", i, got, want)
		}
	}
}

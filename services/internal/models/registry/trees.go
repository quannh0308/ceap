package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

var ErrBadEnsemble = errors.New("bad_ensemble")

type Tree struct {
	Left      []int     `json:"left_children"`
	Right     []int     `json:"right_children"`
	Feature   []int     `json:"split_indices"`
	Threshold []float64 `json:"split_conditions"`
	MissLeft  []int     `json:"default_left"`
}

type Ensemble struct {
	Trees     []Tree
	BaseScore float64
	Features  []string
}

type xgboostFile struct {
	Learner struct {
		FeatureNames []string `json:"feature_names"`
		Param        struct {
			BaseScore string `json:"base_score"`
		} `json:"learner_model_param"`
		Booster struct {
			Model struct {
				Trees []Tree `json:"trees"`
			} `json:"model"`
		} `json:"gradient_booster"`
	} `json:"learner"`
}

func LoadEnsemble(r io.Reader) (*Ensemble, error) {
	var f xgboostFile
	if err := json.NewDecoder(r).Decode(&f); err != nil {
		return nil, fmt.Errorf("load ensemble: %w", err)
	}
	base, err := strconv.ParseFloat(f.Learner.Param.BaseScore, 64)
	if err != nil || base <= 0 || base >= 1 {
		return nil, fmt.Errorf("load ensemble: base_score %q: %w", f.Learner.Param.BaseScore, ErrBadEnsemble)
	}
	e := &Ensemble{Trees: f.Learner.Booster.Model.Trees, BaseScore: base, Features: f.Learner.FeatureNames}
	for i, t := range e.Trees {
		if err := checkTree(t, len(e.Features)); err != nil {
			return nil, fmt.Errorf("load ensemble: tree %d: %w", i, err)
		}
	}
	return e, nil
}

func checkTree(t Tree, features int) error {
	n := len(t.Left)
	if n == 0 || len(t.Right) != n || len(t.Feature) != n || len(t.Threshold) != n || len(t.MissLeft) != n {
		return fmt.Errorf("node arrays differ in length: %w", ErrBadEnsemble)
	}
	for i := range n {
		if t.Left[i] == -1 {
			continue
		}
		if t.Left[i] <= i || t.Left[i] >= n || t.Right[i] <= i || t.Right[i] >= n || t.Feature[i] < 0 || t.Feature[i] >= features {
			return fmt.Errorf("node %d points outside the tree: %w", i, ErrBadEnsemble)
		}
	}
	return nil
}

func (e *Ensemble) Predict(row map[string]float64) float64 {
	values := make([]float64, len(e.Features))
	for i, name := range e.Features {
		v, ok := row[name]
		if !ok {
			v = math.NaN()
		}
		values[i] = v
	}
	margin := math.Log(e.BaseScore / (1 - e.BaseScore))
	for _, t := range e.Trees {
		margin += float64(float32(walkTree(t, values)))
	}
	return 1 / (1 + math.Exp(-margin))
}

func walkTree(t Tree, values []float64) float64 {
	node := 0
	for t.Left[node] != -1 {
		v := values[t.Feature[node]]
		switch {
		case math.IsNaN(v) && t.MissLeft[node] == 1:
			node = t.Left[node]
		case math.IsNaN(v):
			node = t.Right[node]
		case float32(v) < float32(t.Threshold[node]):
			node = t.Left[node]
		default:
			node = t.Right[node]
		}
	}
	return t.Threshold[node]
}

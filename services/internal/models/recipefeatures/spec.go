// Package recipefeatures is the one shared step that turns one event of a recipe into the feature row a
// SageMaker-trained version learned from, and that row into the version's score and chance: the version's frequency
// codes, its clock features, the unit's history from the online feature items, an embedding when the version uses
// one, and its calibrator. The batch serve job writes the version's serving file and its online items from the same
// rules, so a batch row and the same row sent as an event get the same score.
package recipefeatures

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// SpecVersion is the shape of serving.json this package reads.
const SpecVersion = 1

// StoredByEntity means the stored features are kept per scored batch row, keyed by the row's entity key. A serving file
// that keeps them any other way, such as per unit from its last row, cannot give the score batch gave each row.
const StoredByEntity = "entity"

// EntitySep joins the values of several key columns into one entity key, as the serve job's concat_ws does.
const EntitySep = "|"

// DAY is one day in seconds, as the history windows count it.
const DAY = 86400.0

// Spec is what one model version needs to be served per event, as the batch serve job wrote it.
type Spec struct {
	Version      int    `json:"version"`
	RecipeID     string `json:"recipeId"`
	ModelVersion int    `json:"modelVersion"`
	Learner      string `json:"learner"`
	Backend      string `json:"backend"`
	// Features are the model's inputs, in its order.
	Features []string `json:"features"`
	// Numbers maps an r_ feature to its source column.
	Numbers map[string]string `json:"numbers,omitempty"`
	// Categories maps a c_ feature to its source column and the column's type in the table.
	Categories map[string]Column `json:"categories,omitempty"`
	// Codes are each category column's frequency codes, measured on the train window.
	Codes map[string]map[string]float64 `json:"codes,omitempty"`
	// Time is the column the clock features and the history read.
	Time *Clock `json:"time,omitempty"`
	// History is how the h_ features count the unit's earlier rows.
	History *History `json:"history,omitempty"`
	// Stored are features no event column gives, such as an event label's order history. They come from the batch
	// row the event names by its entityKey, as StoredBy says.
	Stored   []string `json:"stored,omitempty"`
	StoredBy string   `json:"storedBy,omitempty"`
	// EntityColumns are the data's own key columns of a scored row, in order; their values cast to text and joined
	// by EntitySep are the row's entity key, so an event may name its row by them instead of an entityKey field.
	EntityColumns []Column `json:"entityColumns,omitempty"`
	// Embedding names the input a version embeds, when it reads e_ features.
	Embedding *Embedding `json:"embedding,omitempty"`
	// Text are the columns a network reads, in order.
	Text       []string   `json:"text,omitempty"`
	Calibrator Calibrator `json:"calibrator"`
	// Online is the partition key of the version's online feature items.
	Online string `json:"online"`
	// Trees is the key of trees.json for a tree version.
	Trees string `json:"trees,omitempty"`
	// Endpoint is the endpoint a network version is served from per event.
	Endpoint    string `json:"endpoint,omitempty"`
	DataVersion int    `json:"dataVersion,omitempty"`
	ScoredAt    string `json:"scoredAt,omitempty"`
}

// Column is a source column and its type as the table holds it, which decides how its value reads as text.
type Column struct {
	Name string `json:"column"`
	Type string `json:"type"`
}

// Clock is the time column; Clock is false when it holds plain numbers rather than times.
type Clock struct {
	Column string `json:"column"`
	Clock  bool   `json:"clock"`
}

// History is the history key column, the amounts and distinct columns, and the windows in days.
type History struct {
	Key      string   `json:"key"`
	Amounts  []string `json:"amounts,omitempty"`
	Distinct []string `json:"distinct,omitempty"`
	Windows  []int    `json:"windows"`
}

// Embedding is the input a version embeds and the model that embeds it.
type Embedding struct {
	Column string `json:"column"`
	Kind   string `json:"kind"`
	Model  string `json:"model"`
	Dims   int    `json:"dims"`
	Prefix string `json:"prefix"`
}

// Calibrator maps a raw score to a chance by isotonic blocks; with no blocks the chance is the score.
type Calibrator struct {
	Method string    `json:"method,omitempty"`
	X      []float64 `json:"x,omitempty"`
	Y      []float64 `json:"y,omitempty"`
}

// ReadSpec parses and checks a serving file.
func ReadSpec(raw []byte) (Spec, error) {
	var s Spec
	if err := json.Unmarshal(raw, &s); err != nil {
		return s, fmt.Errorf("the serving file is not JSON: %w", err)
	}
	return s, s.Check()
}

// Check refuses a serving file this package cannot serve exactly, with the reason.
func (s Spec) Check() error {
	switch {
	case s.Version != SpecVersion:
		return fmt.Errorf("the serving file has shape %d; this code reads shape %d", s.Version, SpecVersion)
	case s.ModelVersion <= 0:
		return fmt.Errorf("the serving file names no model version")
	case len(s.Calibrator.X) != len(s.Calibrator.Y):
		return fmt.Errorf("the calibrator has %d x values and %d y values", len(s.Calibrator.X), len(s.Calibrator.Y))
	case !slices.IsSorted(s.Calibrator.X):
		return fmt.Errorf("the calibrator's x values are not in order")
	case s.Trees == "" && s.Endpoint == "":
		return fmt.Errorf("the serving file names neither trees nor an endpoint")
	}
	for _, f := range s.Features {
		if !s.knows(f) {
			return fmt.Errorf("the serving file does not say how feature %s is built", f)
		}
	}
	return nil
}

func (s Spec) knows(f string) bool {
	switch {
	case slices.Contains(s.Stored, f):
		return true
	case strings.HasPrefix(f, "r_"):
		_, ok := s.Numbers[f]
		return ok
	case strings.HasPrefix(f, "c_"):
		_, ok := s.Categories[f]
		return ok
	case f == "t_hour" || f == "t_weekday":
		return s.Time != nil && s.Time.Clock
	case strings.HasPrefix(f, "h_"):
		return s.History != nil && s.History.Key != ""
	case strings.HasPrefix(f, "e_"):
		return s.Embedding != nil && strings.HasPrefix(f, s.Embedding.Prefix)
	}
	return false
}

// Chance is the calibrated score, as numpy's interp reads the blocks: flat past each end, straight in between.
func (c Calibrator) Chance(score float64) float64 {
	x, y := c.X, c.Y
	if len(x) == 0 {
		return score
	}
	if score <= x[0] {
		return y[0]
	}
	if score >= x[len(x)-1] {
		return y[len(y)-1]
	}
	i, _ := slices.BinarySearch(x, score)
	if x[i] == score {
		return y[i]
	}
	lo, hi := i-1, i
	slope := (y[hi] - y[lo]) / (x[hi] - x[lo])
	return slope*(score-x[lo]) + y[lo]
}

// Key is the serving file of a model version: beside its trees.
func Key(recipeID string, version int) string {
	return fmt.Sprintf("models/%s/%d/serving.json", recipeID, version)
}

// OnlinePK is the partition of a version's online feature items: one per version, so a new version never reads an
// older version's rows.
func OnlinePK(recipeID string, version int) string {
	return fmt.Sprintf("FEATURES#recipe:%s@%d", recipeID, version)
}

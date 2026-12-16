// Package health reads the model health records the monitor job writes and words loop 2 for one model.
package health

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

const (
	Healthy      = "healthy"
	Watch        = "watch"
	Attention    = "attention"
	NotMonitored = "not_monitored"
	Drifted      = "drifted"
	MinRecords   = 500
	NotYet       = "Not monitored yet: the first check runs on the next data version."
)

// Record is one HEALTH# item: what the monitor found for one model on one data version.
type Record struct {
	Ref                  string          `json:"ref"`
	Path                 string          `json:"path"`
	DataVersion          int             `json:"dataVersion"`
	Day                  string          `json:"day"`
	Replay               string          `json:"replay"`
	At                   string          `json:"at"`
	RunID                string          `json:"runId"`
	State                string          `json:"state"`
	Reason               string          `json:"reason"`
	Flags                []string        `json:"flags"`
	Decider              string          `json:"decider"`
	ModelVersion         int             `json:"modelVersion"`
	ReferenceDataVersion int             `json:"referenceDataVersion"`
	ReferenceReplay      string          `json:"referenceReplay"`
	ReferenceBuiltAt     string          `json:"referenceBuiltAt"`
	Versions             map[string]int  `json:"versions"`
	Drift                Drift           `json:"drift"`
	Concept              Concept         `json:"concept"`
	Labels               Labels          `json:"labels"`
	Shadow               Shadow          `json:"shadow"`
	Skew                 map[string]Skew `json:"skew"`
}

type Drift struct {
	Records    *int      `json:"records"`
	TooFew     bool      `json:"tooFew"`
	Features   []Feature `json:"features"`
	Prediction *Feature  `json:"prediction"`
}

type Feature struct {
	Feature    string    `json:"feature"`
	Kind       string    `json:"kind"`
	PSI        float64   `json:"psi"`
	NullPSI    float64   `json:"nullPsi"`
	KS         *float64  `json:"ks"`
	NullKS     *float64  `json:"nullKs"`
	MissingRef float64   `json:"missingRef"`
	MissingNow float64   `json:"missingNow"`
	State      string    `json:"state"`
	Bins       []string  `json:"bins"`
	RefShares  []float64 `json:"refShares"`
	NowShares  []float64 `json:"nowShares"`
}

type Bound struct {
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

type Measure struct {
	Records int     `json:"records"`
	AUC     float64 `json:"auc"`
}

type Concept struct {
	State     string   `json:"state"`
	Reason    string   `json:"reason"`
	NewLabels int      `json:"newLabels"`
	Test      *Measure `json:"test"`
	New       *Measure `json:"new"`
	AUCGap    *Bound   `json:"aucGap"`
}

type Labels struct {
	NewestLabel *string `json:"newestLabel"`
	Waiting     int     `json:"waiting"`
	HorizonDays *int    `json:"horizonDays"`
	Late        bool    `json:"late"`
}

type Side struct {
	AUC      float64 `json:"auc"`
	Interval Bound   `json:"interval"`
}

type Point struct {
	DataVersion       int  `json:"dataVersion"`
	ChampionVersion   *int `json:"championVersion"`
	ChallengerVersion *int `json:"challengerVersion"`
	Records           int  `json:"records"`
	Positives         int  `json:"positives"`
	Champion          Side `json:"champion"`
	Challenger        Side `json:"challenger"`
}

type Shadow struct {
	Table      string  `json:"table"`
	Challenger *int    `json:"challenger"`
	Scored     int     `json:"scored"`
	Points     []Point `json:"points"`
}

type Skew struct {
	PSI            float64 `json:"psi"`
	MissingTrain   float64 `json:"missingTrain"`
	MissingScoring float64 `json:"missingScoring"`
	Skewed         bool    `json:"skewed"`
}

// Store reads the health records of one model, oldest first, and why the gate last skipped a family.
type Store interface {
	ListHealth(ctx context.Context, ref string) ([]Record, error)
	ReadSkip(ctx context.Context, family string) (string, error)
}

// Line is the health of one model in one sentence, for the portfolio.
type Line struct {
	State, Reason string
	DataVersion   int
}

// Newest returns the newest record, or nil.
func Newest(records []Record) *Record {
	if len(records) == 0 {
		return nil
	}
	return &records[len(records)-1]
}

// LineOf words the newest record; no record means the model is not monitored yet.
func LineOf(records []Record) Line {
	r := Newest(records)
	if r == nil {
		return Line{State: NotMonitored, Reason: NotYet}
	}
	return Line{State: r.State, Reason: Verdict(r), DataVersion: r.DataVersion}
}

// Verdict is the first sentence of the model health page.
func Verdict(r *Record) string {
	where := fmt.Sprintf("data version %d", r.DataVersion)
	if r.Path == "program" {
		where = "the weekly check of " + r.Day
	}
	if r.Replay != "" {
		where += " (" + r.Replay + ")"
	}
	switch {
	case r.Drift.TooFew && r.Drift.Records != nil:
		return fmt.Sprintf("Too few records to judge on %s (%d, need %d).", where, *r.Drift.Records, MinRecords)
	case r.State == Attention:
		return "Needs attention on " + where + ": " + r.Reason + "."
	case r.State == Watch:
		return "Watch on " + where + ": " + r.Reason + "."
	case r.State == NotMonitored:
		return "Not monitored on " + where + ": " + r.Reason + "."
	}
	return "Healthy on " + where + ": " + r.Reason + "."
}

// CountDrifted counts the features in state drifted.
func CountDrifted(r *Record) int {
	n := 0
	for i := range r.Drift.Features {
		if r.Drift.Features[i].State == Drifted {
			n++
		}
	}
	return n
}

// FeatureOf reads the feature name a flag such as "drift:price" names.
func FeatureOf(flag string) string {
	return strings.TrimPrefix(flag, "drift:")
}

// SkewedFeatures lists the features with training-serving skew, sorted.
func SkewedFeatures(r *Record) []string {
	out := []string{}
	for name, s := range r.Skew {
		if s.Skewed {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

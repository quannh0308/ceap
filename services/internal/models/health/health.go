// Package health reads the model health records the monitor job writes and words loop 2 for one model.
package health

import (
	"context"
	"fmt"
	"regexp"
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
	Ladder               Ladder          `json:"ladder"`
	Gaps                 *GapsLine       `json:"gaps"`
}

// GapsLine is the summary of the slice error analysis the monitor ran with this record.
type GapsLine struct {
	Confirmed int    `json:"confirmed"`
	Source    string `json:"source"`
}

// Ladder is what the monitor measured for rungs 0 to 2 on the new labels.
type Ladder struct {
	State       string     `json:"state"`
	NewLabels   int        `json:"newLabels"`
	Rule        *RuleGate  `json:"rule"`
	Recalibrate *CalibGate `json:"recalibrate"`
	Retune      *TuneGate  `json:"retune"`
}

type RuleGate struct {
	Gain      float64 `json:"gain"`
	Low       float64 `json:"low"`
	High      float64 `json:"high"`
	Triggered bool    `json:"triggered"`
}

type CalibGate struct {
	Error     float64        `json:"error"`
	Triggered bool           `json:"triggered"`
	Gate      string         `json:"gate"`
	Why       string         `json:"why"`
	Current   float64        `json:"current"`
	New       float64        `json:"new"`
	Low       float64        `json:"low"`
	High      float64        `json:"high"`
	Map       map[string]any `json:"map"`
}

type TuneGate struct {
	TestRate float64 `json:"testRate"`
	NewRate  float64 `json:"newRate"`
	Move     float64 `json:"move"`
	Gate     string  `json:"gate"`
	Why      string  `json:"why"`
	OldCut   float64 `json:"oldCut"`
	NewCut   float64 `json:"newCut"`
	Low      float64 `json:"low"`
	High     float64 `json:"high"`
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
	DataVersion       int      `json:"dataVersion"`
	ChampionVersion   *int     `json:"championVersion"`
	ChallengerVersion *int     `json:"challengerVersion"`
	Records           int      `json:"records"`
	Positives         int      `json:"positives"`
	Champion          Side     `json:"champion"`
	Challenger        Side     `json:"challenger"`
	Gap               *Bound   `json:"gap"`
	ChallengerGain    float64  `json:"challengerGainAtTop"`
	ChampionCalib     *float64 `json:"championCalibration,omitempty"`
	ChallengerCalib   *float64 `json:"challengerCalibration,omitempty"`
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

var FeatureLabels = map[string]string{
	"days_to_delivery": "Days from purchase to delivery", "days_late": "Days late against the promised date",
	"freight_share": "Freight as a share of the price", "item_count": "Items in the order", "price": "Order price",
	"category": "Product category", "photos": "Product photos", "description_length": "Product description length",
	"region": "Buyer region", "past_orders": "Buyer's earlier orders", "past_reviews": "Buyer's earlier reviews",
	"past_written": "Buyer's earlier written reviews", "days_since_prev": "Days since the buyer's last order",
	"chance": "The model's chances",
}

// LabelOf names a feature in plain words.
func LabelOf(feature string) string {
	if l, ok := FeatureLabels[feature]; ok {
		return l
	}
	return strings.ReplaceAll(feature, "_", " ")
}

var flagWord = regexp.MustCompile(`drift:([a-z_]+)|\bconcept\b`)

// Words names the flags of a monitor reason in plain words.
func Words(reason string) string {
	return flagWord.ReplaceAllStringFunc(reason, func(m string) string {
		if m == "concept" {
			return "concept drift"
		}
		return strings.ToLower(LabelOf(strings.TrimPrefix(m, "drift:"))[:1]) + LabelOf(strings.TrimPrefix(m, "drift:"))[1:]
	})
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
		where += " (" + ReplayWords(r.Replay) + ")"
	}
	reason := Words(r.Reason)
	switch {
	case r.Drift.TooFew && r.Drift.Records != nil:
		return fmt.Sprintf("Too few records to judge on %s (%d, need %d).", where, *r.Drift.Records, MinRecords)
	case r.State == Attention:
		return "Needs attention on " + where + ": " + reason + "."
	case r.State == Watch:
		return "Watch on " + where + ": " + reason + "."
	case r.State == NotMonitored:
		return "Not monitored on " + where + ": " + reason + "."
	}
	return "Healthy on " + where + ": " + reason + "."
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

var plantedShift = regexp.MustCompile(`^planted: \+(\d+) days on ([a-z0-9_]+)\b`)

// ReplayWords says a replay label in plain words: a planted shift on a feature reads as a test shift CEAP added on
// purpose, named by the feature's label.
func ReplayWords(label string) string {
	m := plantedShift.FindStringSubmatchIndex(label)
	if m == nil {
		return label
	}
	days, feature := label[m[2]:m[3]], label[m[4]:m[5]]
	return "planted: a test copy where CEAP added " + days + " days to the " + strings.ToLower(LabelOf(feature)) + " on purpose" + label[m[1]:]
}

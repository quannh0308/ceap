// Package memo builds the one-page decision memo: six parts, every number a frozen pin.
package memo

import (
	"context"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

const (
	StateDraft   = "draft"
	StateShared  = "shared"
	StateDecided = "decided"
	UnitCount    = "count"
	UnitShare    = "share"
	GainBar      = 0.10
	SmallSample  = 100
	IntervalKind = "predictive"
	ReadoutKind  = "readout"
)

// KnownLimits names the rule bands that doc 13 Known limits says give a count that is likely too high, with the reason.
var KnownLimits = map[string]string{
	"not delivered when reviewed": "open orders get the rate of orders that were reviewed before delivery, and those orders may differ from them",
}

type Source struct {
	Kind, Family, ID string
}

// Number is one pinned value with its display text.
type Number struct {
	Pin   string  `json:"pin"`
	Label string  `json:"label"`
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	Text  string  `json:"text"`
}

type Bar struct {
	Label     string  `json:"label"`
	Value     float64 `json:"value"`
	Highlight bool    `json:"highlight,omitempty"`
}

type Chart struct {
	Title string `json:"title"`
	Pin   string `json:"pin"`
	Note  string `json:"note"`
	Bars  []Bar  `json:"bars"`
}

type Part struct {
	Key    string   `json:"key"`
	Title  string   `json:"title"`
	Text   string   `json:"text"`
	Items  []string `json:"items,omitempty"`
	Charts []Chart  `json:"charts,omitempty"`
}

// Case is a second, cautious count beside the main one: the same records at the rate of another band.
type Case struct {
	Band string  `json:"band"`
	Rate Number  `json:"rate"`
	Mid  float64 `json:"mid"`
	Low  float64 `json:"low"`
	High float64 `json:"high"`
}

// Decided is the newest decision on a memo or its proposal, read from the audit trail.
type Decided struct {
	Verb    string    `json:"verb"`
	Text    string    `json:"text"`
	At      time.Time `json:"at"`
	Who     string    `json:"who"`
	Entry   string    `json:"entry"`
	Version int       `json:"version"`
}

type Interval struct {
	Kind          string  `json:"kind"`
	Mid           float64 `json:"mid"`
	Low           float64 `json:"low"`
	High          float64 `json:"high"`
	Pin           string  `json:"pin"`
	LikelyTooHigh string  `json:"likelyTooHigh,omitempty"`
	Cautious      *Case   `json:"cautious,omitempty"`
	Text          string  `json:"text"`
}

type Change struct {
	Label  string `json:"label"`
	Before string `json:"before"`
	After  string `json:"after"`
}

// Memo is one version of a memo as it is stored.
type Memo struct {
	ID       string    `json:"id"`
	Version  int       `json:"version"`
	Title    string    `json:"title"`
	Source   Source    `json:"source"`
	State    string    `json:"state"`
	FrozenAt time.Time `json:"frozenAt"`
	Words    string    `json:"words"`
	Summary  string    `json:"summary"`
	Parts    []Part    `json:"parts"`
	Numbers  []Number  `json:"numbers"`
	Interval *Interval `json:"interval,omitempty"`
	Changed  []Change  `json:"changed"`
	Decision string    `json:"decision,omitempty"`
	Decided  *Decided  `json:"decided,omitempty"`
	Period   string    `json:"period,omitempty"`
	Outcome  string    `json:"outcomePin,omitempty"`
}

// Band is one rule band with its rate on the training examples.
type Band struct {
	Label            string
	Rate             Number
	Examples         int64
	Count, Positives *Number
}

// Action is the action a memo proposes, with the records it treats and the chance of each.
type Action struct {
	ID, Title, Unit, Blocked, Kind string
	Treated, Chance                Number
	Band                           *Band
	Holdout                        bool
}

// Readout is a measured uplift against a control group.
type Readout struct {
	Uplift, Low, High Number
	From, To          string
	Simulated         bool
}

// Facts are what the memo is built from; the caller has pinned every number in them.
type Facts struct {
	Source   Source
	Title    string
	Outcome  string
	Noun     string
	Base     Number
	Examples Number
	Bands    []Band
	BandsPin string
	Decider  string
	Model    string
	Gain     *Number
	Action   *Action
	Limits   []string
	Risks    []string
	Trust    []string
	Readout  *Readout
	Asker    string
	Period   string
	AsOf     string
}

// Pinner writes the derived pins of the memo's own arithmetic; DerivedNote keeps what the number means with it.
type Pinner interface {
	Derived(ctx context.Context, label, formula string, inputs []string, value float64) (pin.Pin, error)
	DerivedNote(ctx context.Context, label, formula string, inputs []string, value float64, params map[string]string) (pin.Pin, error)
}

// FormatValue writes a value the way the memo and the report show it: a count of 10 or more as a whole number, a smaller one with one decimal.
func FormatValue(v float64, unit string) string {
	if unit == UnitShare {
		return strconv.FormatFloat(100*v, 'f', 1, 64) + "%"
	}
	if math.Abs(v) < 10 && v != math.Round(v) {
		return strings.TrimSuffix(strconv.FormatFloat(v, 'f', 1, 64), ".0")
	}
	return formatCount(math.Round(v))
}

func formatCount(v float64) string {
	s := strconv.FormatInt(int64(math.Abs(v)), 10)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if v < 0 {
		return "-" + b.String()
	}
	return b.String()
}

// NewNumber makes a number from a pin.
func NewNumber(p pin.Pin, unit string) Number {
	v := pin.Number(&p)
	return Number{Pin: p.ID, Label: p.Label, Value: v, Unit: unit, Text: FormatValue(v, unit)}
}

// Diff lists the numbers whose display text changed between two versions, matched by label.
func Diff(before, after []Number) []Change {
	old := map[string]string{}
	for _, n := range before {
		old[n.Label] = n.Text
	}
	out := []Change{}
	for _, n := range after {
		if was, ok := old[n.Label]; ok && was != n.Text {
			out = append(out, Change{Label: n.Label, Before: was, After: n.Text})
		}
	}
	return out
}

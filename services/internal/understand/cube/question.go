package cube

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	MethodAggregate = "aggregate"
	MethodChange    = "natural_experiment"
	MethodModel     = "model"
	MethodTest      = "holdout_test"

	ReadyNow        = "ready"
	NeedsEnrichment = "needs_enrichment"
	NeedsTest       = "needs_test"
	CannotAnswer    = "cannot_answer"

	StrengthObserved  = "observed"
	StrengthEstimated = "estimated_from_change"
	StrengthProven    = "proven_by_test"

	MinQuestionRows   = 1000
	MinQuestionEvents = 20
	MaxPhrased        = 20
	EngineFormat      = 14
	EngineCapUSD      = 1.0
)

// Question is one question the engine asks of a family for one goal and role: its template, its filled slots, what
// it needs and how it is answered, with its three scores and the reason for each.
type Question struct {
	ID            string            `json:"id"`
	Goal          string            `json:"goal"`
	Role          string            `json:"role"`
	Shape         string            `json:"shape"`
	Text          string            `json:"text"`
	Template      string            `json:"template"`
	Slots         map[string]string `json:"slots"`
	Metric        string            `json:"metric"`
	Formula       string            `json:"formula"`
	Columns       []string          `json:"columns"`
	Enrichment    []string          `json:"enrichment,omitempty"`
	Method        string            `json:"method"`
	CostUSD       float64           `json:"costUsd"`
	Readiness     string            `json:"readiness"`
	Value         float64           `json:"value"`
	Confidence    float64           `json:"confidence"`
	Actionability float64           `json:"actionability"`
	Lever         string            `json:"lever,omitempty"`
	Why           [3]string         `json:"why"`
	Score         float64           `json:"score"`
	Rank          int               `json:"rank"`
	Test          *Test             `json:"test,omitempty"`
}

// Answer is what the engine found for one question: every number it may say is in Numbers, read from its SQL.
type Answer struct {
	QuestionID string             `json:"questionId"`
	Strength   string             `json:"strength"`
	SQL        []string           `json:"sql"`
	Numbers    map[string]float64 `json:"numbers"`
	Band       *Band              `json:"band,omitempty"`
	Text       string             `json:"text"`
	Where      string             `json:"where,omitempty"`
	Limits     []string           `json:"limits,omitempty"`
	Phrased    bool               `json:"phrased"`
}

// Band is the noise of a metric before a change: the lowest and highest month-on-same-month change, in percent.
type Band struct {
	LowPct  float64 `json:"lowPct"`
	HighPct float64 `json:"highPct"`
	Months  int     `json:"months"`
}

// Test is a holdout test the engine proposes when no change in the data answers a question of effect.
type Test struct {
	Unit     string `json:"unit"`
	Size     string `json:"size"`
	Duration string `json:"duration"`
	Who      string `json:"who"`
}

// Asked is one question with its answer.
type Asked struct {
	Question Question `json:"question"`
	Answer   Answer   `json:"answer"`
}

// Questions are what the engine asked of one family version for its role, ranked, with what it cannot answer.
type Questions struct {
	Dataset   string   `json:"dataset"`
	Version   int      `json:"version"`
	Shape     string   `json:"shape"`
	Role      string   `json:"role"`
	RolePick  string   `json:"rolePick"`
	Roles     []Role   `json:"roles"`
	Goals     []string `json:"goals"`
	Asked     []Asked  `json:"asked"`
	Cannot    []string `json:"cannot"`
	CostUSD   float64  `json:"costUsd"`
	Queries   int      `json:"queries"`
	CubeAt    string   `json:"cubeAt"`
	Format    int      `json:"format"`
	Stopped   string   `json:"stopped,omitempty"`
	ModelUsed bool     `json:"modelUsed"`
	AskedAt   string   `json:"askedAt,omitempty"`
	// Enrichments are the outside sources a ranked question needs, with the questions each one unlocks.
	Enrichments []Proposal `json:"enrichments,omitempty"`
	// Checks say for each known source whether this data needs it, and why.
	Checks []NeedCheck `json:"checks,omitempty"`
	// Inputs names the sources and models the run read besides the cube.
	Inputs string `json:"inputs,omitempty"`
	// Guidance is the guidance program a trip family's guidance test proposes, once the zone neighbour table is loaded.
	Guidance *Guidance `json:"guidance,omitempty"`
}

// NeedCheck is whether a family's data needs one outside source, with the evidence.
type NeedCheck struct {
	Source string `json:"source"`
	Needed bool   `json:"needed"`
	Reason string `json:"reason"`
}

// numbers collects the numbers an answer may say; each is stored as the text shows it.
type numbers map[string]float64

// newNumbers starts an answer's numbers with zero, which hours (":00") and "above 0" use.
func newNumbers() numbers { return numbers{"zero": 0} }

func (n numbers) put(name string, v float64, digits int) float64 {
	r := round(v, digits)
	n[name] = r
	return r
}

// fmtN writes a number as the answer shows it: digits after the point, a comma every three digits.
func fmtN(v float64, digits int) string {
	if v < 0 {
		return "-" + fmtN(-v, digits)
	}
	if digits == 0 {
		return count(v)
	}
	s := strconv.FormatFloat(v, 'f', digits, 64)
	whole, frac, _ := strings.Cut(s, ".")
	return count(mustFloat(whole)) + "." + frac
}

func mustFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func pctN(n numbers, name string, share float64) string {
	return fmtN(n.put(name, 100*share, 1), 1) + "%"
}

func signed(v float64) string {
	if v > 0 {
		return "+" + fmtN(v, 1) + "%"
	}
	return fmtN(v, 1) + "%"
}

// Grounded is whether every number in a text is one of the answer's numbers, as the text writes it.
func Grounded(text string, n map[string]float64) error {
	for _, tok := range groundNumber.FindAllString(text, -1) {
		clean := strings.ReplaceAll(tok, ",", "")
		v, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			continue
		}
		digits := 0
		if _, frac, ok := strings.Cut(clean, "."); ok {
			digits = len(frac)
		}
		if !hasNumber(n, v, digits) {
			return fmt.Errorf("the number %s is not in the answer's numbers", tok)
		}
	}
	return nil
}

func hasNumber(n map[string]float64, v float64, digits int) bool {
	for _, x := range n {
		if x = math.Abs(x); round(x, digits) == x && math.Abs(x-v) < 1e-9 {
			return true
		}
	}
	return false
}

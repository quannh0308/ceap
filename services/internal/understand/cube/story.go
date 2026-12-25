package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	MaxStatements = 6
	UnitCount     = "count"
	UnitShare     = "share"
	UnitChange    = "change"
	UnitMph       = "mph"
	UnitUSD       = "usd"
	UnitPerMile   = "usd_per_mile"
	UnitRate      = "rate"
	UnitDays      = "days"
	ChartLine     = "line"
	ChartBar      = "bar"
)

// Point is one bar or one point of a statement's chart.
type Point struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

// Statement is one numbered line of the data story: one number, what it is out of, its SQL and its chart.
type Statement struct {
	ID          string  `json:"id"`
	Text        string  `json:"text"`
	Value       float64 `json:"value"`
	Unit        string  `json:"unit"`
	Denominator string  `json:"denominator"`
	SQL         string  `json:"sql"`
	Cells       string  `json:"cells"`
	Chart       string  `json:"chart,omitempty"`
	Points      []Point `json:"points,omitempty"`
	// Size ranks the statement: the size of the change over the range, then the share of rows it covers.
	Size float64 `json:"size"`
}

// Story is the data story of one dataset version, its clean rules with their counts and its field starts.
type Story struct {
	Dataset     string      `json:"dataset"`
	Version     int         `json:"version"`
	Shape       string      `json:"shape"`
	ShapeLine   string      `json:"shapeLine"`
	Rows        int64       `json:"rows"`
	CleanRows   int64       `json:"cleanRows"`
	Statements  []Statement `json:"statements"`
	CleanDrop   string      `json:"cleanDrop,omitempty"`
	CleanByYear []Point     `json:"cleanByYear,omitempty"`
	Repeats     string      `json:"repeats,omitempty"`
	Rules       []RuleCount `json:"rules"`
	Starts      []Start     `json:"starts"`
	CubeAt      string      `json:"cubeAt"`
	// Format is the story's wording version; a story told by older code is told again.
	Format int `json:"format"`
	// Named is whether the story read its places by zone name; a story told before the zone lookup loaded is told again.
	Named bool `json:"named,omitempty"`
}

// StoryFormat names the wording of the stories this code tells.
const StoryFormat = 14

var causeWords = regexp.MustCompile(`(?i)\b(because|leads? to|causes?|caused|drives?|driven)\b`)

// CheckWording refuses a claim about a metric that states a cause; a sentence about why CEAP cannot answer passes.
func CheckWording(text string, proven bool) error {
	if proven {
		return nil
	}
	for _, sentence := range strings.Split(text, ". ") {
		if causeWords.MatchString(sentence) && !strings.Contains(strings.ToLower(sentence), "cannot") {
			return fmt.Errorf("the sentence %q states a cause that no test proved", sentence)
		}
	}
	return nil
}

// rank orders statements most important first and keeps at most six that pass the wording check.
func rank(all []Statement) []Statement {
	var out []Statement
	for i := range all {
		if CheckWording(all[i].Text, false) == nil {
			out = append(out, all[i])
		}
	}
	slices.SortStableFunc(out, func(a, b Statement) int { return cmp.Compare(b.Size, a.Size) })
	return out[:min(len(out), MaxStatements)]
}

// Tell reads the cube of a built version and tells its story. The statements, the rule counts and the field
// starts read the cube at the same time, so the story fits in one request.
func Tell(ctx context.Context, q readout.QueryRunner, p Plan, st State, names PlaceNames) (Story, error) {
	s := Story{Dataset: p.Dataset, Version: p.Version, Shape: p.Shape, Rows: st.Rows, CleanRows: st.CleanRows, CubeAt: st.At, Format: StoryFormat, Named: len(names) > 0}
	var all []Statement
	var told, counted, started error
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		all, told = tellShape(ctx, q, p, st, &s, names)
	}()
	go func() {
		defer wg.Done()
		s.Rules, counted = countRules(ctx, q, p, st)
	}()
	go func() {
		defer wg.Done()
		s.Starts, started = findStarts(ctx, q, p)
	}()
	wg.Wait()
	if err := errors.Join(told, counted, started); err != nil {
		return Story{}, err
	}
	s.Statements = rank(all)
	s.ShapeLine = ShapeLine(p, "")
	return s, nil
}

func tellShape(ctx context.Context, q readout.QueryRunner, p Plan, st State, s *Story, names PlaceNames) ([]Statement, error) {
	switch p.Shape {
	case ShapeTrip:
		return tellTrip(ctx, q, p, s, names)
	case ShapeSnapshot:
		return tellSnapshot(ctx, q, p)
	case ShapeTransaction:
		return tellTransaction(ctx, q, p)
	case ShapeLog:
		return tellLog(ctx, q, p, st, s)
	case ShapeMeasure:
		return tellMeasure(ctx, q, p, p.Places)
	}
	return nil, nil
}

// ShapeLine names the shape in one line, with what one row is and what the columns that made the shape hold, in plain words.
func ShapeLine(p Plan, noun string) string {
	row := func(fallback string) string {
		if noun == "" || noun == "row" {
			return fallback
		}
		return noun
	}
	switch p.Shape {
	case ShapeTrip:
		return fmt.Sprintf("One row per %s, with its start time, pickup place and fare.", row("trip"))
	case ShapeSnapshot:
		return fmt.Sprintf("One row per %s, with %s%s.", row("customer"), snapshotOutcome(p.Outcome), tenureWords(p.Tenure))
	case ShapeTransaction:
		return fmt.Sprintf("One row per %s, with its time and amount.", row("transaction"))
	case ShapeLog:
		return fmt.Sprintf("One row per %s, with its time, level and message template.", row("log line"))
	case ShapeMeasure:
		return fmt.Sprintf("One row per %s, with its day, what it measures and its value.", row("reading"))
	}
	return ""
}

// snapshotOutcome reads a snapshot's outcome column as what happened to the customer: churn reads "whether they left".
func snapshotOutcome(outcome string) string {
	w := strings.ToLower(words(outcome))
	if w == "" || strings.Contains(w, "churn") {
		return "whether they left"
	}
	return "their " + w
}

func tenureWords(tenure string) string {
	if tenure == "" {
		return ""
	}
	return " and how long they stayed"
}

func words(col string) string { return strings.TrimPrefix(strings.ReplaceAll(col, "_", " "), " ") }

// count writes 13733576 as "13,733,576".
func count(n float64) string {
	s := strconv.FormatInt(int64(math.Round(n)), 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		return "-" + s
	}
	return s
}

func pct(share float64) string { return strconv.FormatFloat(100*share, 'f', 1, 64) + "%" }

func change(from, to float64) float64 {
	if from == 0 {
		return 0
	}
	return to/from - 1
}

func moved(c float64) string {
	if c < 0 {
		return "fell " + pct(-c)
	}
	if c >= 9 {
		return "grew " + strconv.FormatFloat(1+c, 'f', 1, 64) + " times"
	}
	return "rose " + pct(c)
}

func round(v float64, digits int) float64 {
	p := math.Pow(10, float64(digits))
	return math.Round(v*p) / p
}

func money(v float64) string { return strconv.FormatFloat(v, 'f', 2, 64) + " USD" }

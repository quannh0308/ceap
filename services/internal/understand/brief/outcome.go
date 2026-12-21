package brief

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	OutcomeBuiltIn     = "built_in"
	OutcomeLearnable   = "learnable"
	OutcomeLearned     = "learned"
	OutcomeCannotLearn = "cannot_learn"
	OutcomeFailed      = "failed"
	DefaultHorizon     = 30
	MinPositives       = 10
	MaxBaseRate        = 0.95
	MinBaseRate        = 0.01
	RepeatDays         = 180
)

var (
	ErrNotPinned = errors.New("label query is not pinned to the family's versions")
	ErrLeak      = errors.New("label reads a column the model also reads as a feature")
	dsRef        = regexp.MustCompile(`"ds_([a-z0-9_]+)"( WHERE _dataset_version = (\d+))?`)
)

// Outcome is what a goal is measured by: a built-in brain outcome or a label the stage model wrote.
type Outcome struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	State     string `json:"state"`
	Reason    string `json:"reason,omitempty"`
	SQL       string `json:"sql,omitempty"`
	Examples  int64  `json:"examples,omitempty"`
	Positives int64  `json:"positives,omitempty"`
	Basis     string `json:"basis,omitempty"`
	App       string `json:"app,omitempty"`
	Spec      *Label `json:"spec,omitempty"`
}

// Label is a goal's own outcome, as the brain learns it.
type Label = brain.Custom

// PinnedTo says whether every table the SQL reads is pinned to the version the family holds.
func PinnedTo(sql string, versions map[string]int) error {
	refs := dsRef.FindAllStringSubmatch(sql, -1)
	if len(refs) == 0 {
		return fmt.Errorf("%w: it reads no dataset", ErrNotPinned)
	}
	for _, m := range refs {
		want, ok := versions[m[1]]
		if !ok || m[3] == "" || m[3] != strconv.Itoa(want) {
			return fmt.Errorf("%w: %s", ErrNotPinned, m[1])
		}
	}
	return nil
}

// ScreenLeak rejects a label condition that reads a column the brain uses as a feature of the same order.
func ScreenLeak(p brain.Plan, l Label) error {
	for _, col := range featureColumns(p)[l.Table] {
		if col != "" && mentions(l.Condition, col) {
			return fmt.Errorf("%w: %s", ErrLeak, col)
		}
	}
	return nil
}

func featureColumns(p brain.Plan) map[string][]string {
	out := map[string][]string{}
	add := func(t *brain.Table, cols ...string) {
		if t != nil {
			out[t.Dataset] = append(out[t.Dataset], cols...)
		}
	}
	if p.Orders != nil {
		add(p.Orders, p.Orders.Delivered, p.Orders.Estimated)
	}
	if p.Lines != nil {
		add(p.Lines, p.Lines.Amount, p.Lines.Freight)
	}
	if p.Products != nil {
		add(p.Products, p.Products.Category, p.Products.Photos, p.Products.Description)
	}
	if p.People != nil {
		add(p.People, p.People.Region)
	}
	return out
}

func mentions(condition, col string) bool {
	re := regexp.MustCompile(`(?i)(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(col) + `([^A-Za-z0-9_]|$)`)
	return re.MatchString(condition)
}

// BuildLabel turns a goal claim's table and condition into a label on the brain's orders, or says why it cannot.
func BuildLabel(f home.Family, p brain.Plan, c Claim) (label Label, sql string, err error) {
	return CheckLabel(f, p, c.Table, c.Condition, c.HorizonDays)
}

// CheckLabel runs a label through the read-only validator, the version pin and the leak screen; an error is the reason it is not accepted.
func CheckLabel(f home.Family, p brain.Plan, table, condition string, horizonDays int) (label Label, sql string, err error) {
	t := f.Table(table)
	if t.Dataset == "" {
		return Label{}, "", fmt.Errorf("%w: no table for the goal", check.ErrBadRule)
	}
	if err := check.ValidateRule(condition, columnNames(t)); err != nil {
		return Label{}, "", err
	}
	l := Label{Table: t.Dataset, Version: t.Version, Condition: condition, HorizonDays: horizonDays}
	if l.HorizonDays == 0 {
		l.HorizonDays = DefaultHorizon
	}
	if p.Orders != nil && hasColumn(f, t.Dataset, p.Orders.Key) {
		l.Key = p.Orders.Key
		l.Time = timeOf(t)
	}
	sql = labelSQL(f, p, l)
	if err := PinnedTo(sql, f.Versions()); err != nil {
		return Label{}, "", err
	}
	return l, sql, ScreenLeak(p, l)
}

func timeOf(t business.Table) string {
	for n := range t.Columns {
		c := &t.Columns[n]
		if business.IsTime(*c) {
			return c.Name
		}
	}
	return ""
}

func labelSQL(f home.Family, p brain.Plan, l Label) string {
	t := f.Table(l.Table)
	if l.Key == "" || p.Orders == nil {
		return fmt.Sprintf("SELECT count(*), sum(CASE WHEN (%s) THEN 1 ELSE 0 END) FROM %s a", l.Condition, business.Pin(t))
	}
	key := business.Quote(l.Key)
	orders := business.Pin(f.Table(p.Orders.Dataset))
	return fmt.Sprintf("SELECT count(*), count(h.k) FROM (SELECT DISTINCT CAST(%s AS varchar) AS k FROM %s o) o "+
		"LEFT JOIN (SELECT DISTINCT CAST(%s AS varchar) AS k FROM %s a WHERE (%s)) h ON h.k = o.k", key, orders, key, business.Pin(t), l.Condition)
}

// BuildOutcome decides how a goal is measured: a built-in outcome, a label the brain can learn, or the reason it cannot.
func BuildOutcome(ctx context.Context, q readout.QueryRunner, f home.Family, p brain.Plan, c Claim) Outcome {
	if c.Outcome != "" {
		return builtIn(f, p, c.Outcome)
	}
	name := "goal-" + Slug(c.Text)
	l, sql, err := BuildLabel(f, p, c)
	if fit := fittingOutcome(strings.ToLower(c.Text + " " + c.Sentence)); err != nil && fit != "" {
		return builtIn(f, p, fit)
	}
	if err != nil {
		return Outcome{Name: name, Label: c.Text, State: OutcomeFailed, Reason: err.Error(), SQL: sql}
	}
	o := Outcome{Name: name, Label: c.Text, State: OutcomeLearnable, SQL: sql, Spec: &l}
	rows, err := q.RunQuery(ctx, sql, nil)
	nums, ok := readNumbers(rows)
	if err != nil || !ok || len(nums) < 2 {
		o.State, o.Reason = OutcomeFailed, "the label query returned no counts"
		return o
	}
	o.Examples, o.Positives = int64(nums[0]), int64(nums[1])
	switch {
	case l.Key == "":
		o.State, o.Reason = OutcomeCannotLearn, noKeyReason(p)
	case o.Positives < MinPositives || o.Examples-o.Positives < MinPositives:
		o.State, o.Reason = OutcomeFailed, fmt.Sprintf("%s positives in %s examples; CEAP's models need %d of each", count(float64(o.Positives)), count(float64(o.Examples)), MinPositives)
	}
	return CheckBaseRate(o)
}

// NoOrderKey is why a label on a table without the order key cannot be learned.
const NoOrderKey = "CEAP's models learn order outcomes, and this table has no order key"

func noKeyReason(p brain.Plan) string {
	if p.Orders == nil {
		return NoLearner
	}
	return NoOrderKey
}

// CheckBaseRate marks a learnable label whose base rate is above 95% or below 1% as one CEAP cannot learn from.
func CheckBaseRate(o Outcome) Outcome {
	if o.Examples == 0 || o.State != OutcomeLearnable && o.State != OutcomeLearned {
		return o
	}
	rate := float64(o.Positives) / float64(o.Examples)
	if rate <= MaxBaseRate && rate >= MinBaseRate {
		return o
	}
	few := "negatives"
	if rate < MinBaseRate {
		few = "positives"
	}
	o.State = OutcomeCannotLearn
	o.Reason = fmt.Sprintf("too few %s to learn from: %s positives in %s examples, base rate %s", few, count(float64(o.Positives)), count(float64(o.Examples)), share(float64(o.Positives), float64(o.Examples)))
	return o
}

func builtIn(f home.Family, p brain.Plan, name string) Outcome {
	for oi := range p.Outcomes {
		o := p.Outcomes[oi]
		if o.Name != name {
			continue
		}
		if o.Missing != "" {
			return Outcome{Name: name, Label: o.Label, State: OutcomeCannotLearn, Reason: missingReason(f, name, o.Missing)}
		}
		return Outcome{Name: name, Label: o.Label, State: OutcomeBuiltIn}
	}
	return Outcome{Name: name, State: OutcomeCannotLearn, Reason: "not a built-in outcome"}
}

// Slug makes a short id from a goal's words.
func Slug(text string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(text) {
		ok := r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
		switch {
		case ok:
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}

func missingReason(f home.Family, name, missing string) string {
	if name != brain.Repurchase {
		return "needs " + missing
	}
	return RepeatReason(f, missing)
}

// RepeatReason says why a repeat order cannot be learned: the data spans less time than the repeat window, or the missing part.
func RepeatReason(f home.Family, missing string) string {
	from, to, ok := timeSpan(f)
	if ok && to.Sub(from) < RepeatDays*24*time.Hour {
		days := int(to.Sub(from).Hours()/24) + 1
		return fmt.Sprintf("the data covers %s (%s to %s), and a repeat order needs %d days", spanWords(days), from.Format(time.DateOnly), to.Format(time.DateOnly), RepeatDays)
	}
	return "needs " + missing
}

func spanWords(days int) string {
	if days < 45 {
		return fmt.Sprintf("%d days", days)
	}
	return fmt.Sprintf("about %d months", (days+15)/30)
}

func timeSpan(f home.Family) (from, to time.Time, ok bool) {
	for _, m := range f.Members {
		for n := range m.Columns {
			c := &m.Columns[n]
			if !business.IsTime(*c) || c.Min == nil || c.Max == nil {
				continue
			}
			lo, okLo := parseTime(*c.Min)
			hi, okHi := parseTime(*c.Max)
			if okLo && okHi && hi.After(lo) && (!ok || hi.Sub(lo) > to.Sub(from)) {
				from, to, ok = lo, hi, true
			}
		}
	}
	return from, to, ok
}

var timeLayouts = []string{time.RFC3339, time.DateTime, "2006-01-02 15:04", time.DateOnly, "1/2/2006 15:04", "1/2/2006"}

func parseTime(v string) (time.Time, bool) {
	v = strings.TrimSpace(v)
	for _, l := range timeLayouts {
		if t, err := time.Parse(l, v); err == nil {
			return t, true
		}
	}
	if len(v) >= 10 {
		if t, err := time.Parse(time.DateOnly, v[:10]); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

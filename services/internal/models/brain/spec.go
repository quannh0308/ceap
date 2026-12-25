package brain

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	KindColumn       = "column"
	KindEvent        = "event"
	RuleFlag         = "flag"
	RuleCard         = "card"
	RuleCategory     = "category"
	MaxCategories    = 1000
	MinTrainCount    = 500
	MinTestPositives = 100
	MaxFeatures      = 200
)

var (
	idName       = regexp.MustCompile(`(id|_index|_key)$`)
	partyName    = regexp.MustCompile(`^(user|customer|client|account|card|merchant|person|holder)s?$`)
	codeName     = regexp.MustCompile(`(^mcc$|code$|type$|category|^zip)`)
	amountName   = regexp.MustCompile(`(amount|amt|price|value|fare|total|sum)`)
	distinctName = regexp.MustCompile(`(^merchant(_?id|_?key|_?name)?$|^mcc$|category|^(shop|store|dest)(_?id)?$|name_?dest)`)
	numberType   = regexp.MustCompile(`^(int|bigint|smallint|tinyint|double|float|decimal)`)
	columnName   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_ ]{0,127}$`)
)

// SpecLabel is what makes a row positive: a condition on the entity row, or a matching event within the horizon.
type SpecLabel struct {
	Kind      string `json:"kind"`
	Table     string `json:"table"`
	Version   int    `json:"version"`
	Condition string `json:"condition"`
	Match     string `json:"match,omitempty"`
	At        string `json:"at,omitempty"`
}

// SpecEntity is the table, key and time of the rows an outcome is about.
type SpecEntity struct {
	Table string   `json:"table"`
	Key   []string `json:"key"`
	Time  string   `json:"time"`
}

// SpecRule names the rules baseline a model must beat.
type SpecRule struct {
	Kind     string   `json:"kind"`
	Columns  []string `json:"columns,omitempty"`
	Amount   string   `json:"amount,omitempty"`
	Code     string   `json:"code,omitempty"`
	Merchant string   `json:"merchant,omitempty"`
}

// Spec is one outcome to learn, with the columns its default features read; the brain job builds from it alone.
type Spec struct {
	Name        string            `json:"name"`
	Dataset     string            `json:"dataset"`
	Label       SpecLabel         `json:"label"`
	Entity      SpecEntity        `json:"entity"`
	History     map[string]string `json:"history,omitempty"`
	Population  string            `json:"population,omitempty"`
	Leakage     []string          `json:"leakage"`
	Numbers     []string          `json:"numbers"`
	Categories  []string          `json:"categories"`
	Amounts     []string          `json:"amounts"`
	Distinct    []string          `json:"distinct"`
	Rule        SpecRule          `json:"rule"`
	HorizonDays int               `json:"horizonDays,omitempty"`
	Cutoff      string            `json:"cutoff,omitempty"`
}

// LabelSpec turns a label column the miner found into an outcome spec over the label's own table.
func LabelSpec(f home.Family, l business.Label) Spec {
	t := f.Table(l.Dataset)
	var leakage []string
	for _, leak := range l.Leakage {
		if leak.Dataset == l.Dataset {
			leakage = append(leakage, leak.Column)
		}
	}
	return buildSpec(f, t, specInput{name: "label-" + l.Dataset + "-" + l.Column, condition: positiveCondition(t, l), leakage: leakage,
		label: l.Column, rule: l.Rule, history: historyKey(f, t)})
}

// AddLeakage marks columns as leakage and takes them out of every feature role, so a stored spec learns again
// without a column found to give its label away.
func (s *Spec) AddLeakage(columns []string) {
	for _, c := range columns {
		if !slices.Contains(s.Leakage, c) {
			s.Leakage = append(s.Leakage, c)
		}
		for _, role := range []*[]string{&s.Numbers, &s.Categories, &s.Amounts, &s.Distinct} {
			*role = slices.DeleteFunc(*role, func(n string) bool { return n == c })
		}
	}
}

type specInput struct {
	name, condition, population, label, rule, history string
	leakage                                           []string
}

// InputSpec is an outcome a person or a goal names directly: a condition on a family table, with its population and leakage.
func InputSpec(f home.Family, in SpecRequest) (spec Spec, reason string) {
	t := f.Table(in.Table)
	if t.Dataset == "" {
		return Spec{}, fmt.Sprintf("table %s is not in the family of %s", in.Table, f.ID)
	}
	history := in.History
	if history == "" {
		history = historyKey(f, t)
	}
	s := buildSpec(f, t, specInput{name: in.Name, condition: in.Condition, population: in.Population, leakage: in.Leakage, history: history})
	if in.Rule != "" {
		s.Rule = SpecRule{Kind: RuleCategory, Columns: []string{in.Rule}}
	}
	return s, s.Check(t, 0)
}

// SpecRequest is an outcome a person names: the table, label condition, population, leakage, history key and rule column.
type SpecRequest struct {
	Name, Table, Condition, Population, History, Rule string
	Leakage                                           []string
}

func buildSpec(f home.Family, t business.Table, in specInput) Spec {
	s := Spec{Name: in.name, Dataset: f.ID, Population: in.population, Leakage: in.leakage,
		Label:  SpecLabel{Kind: KindColumn, Table: t.Dataset, Version: t.Version, Condition: in.condition},
		Entity: SpecEntity{Table: t.Dataset, Key: t.Key, Time: t.Time}}
	if s.Leakage == nil {
		s.Leakage = []string{}
	}
	if in.history != "" {
		s.History = map[string]string{"key": in.history}
	}
	s.pickColumns(f, t, business.Label{Column: in.label, Rule: in.rule})
	return s
}

func positiveCondition(t business.Table, l business.Label) string {
	c, _ := t.Column(l.Column)
	switch {
	case c.Type == "boolean":
		return fmt.Sprintf("%s = %s", l.Column, strings.ToLower(l.Positive))
	case numberType.MatchString(c.Type):
		if _, err := strconv.ParseFloat(l.Positive, 64); err == nil {
			return fmt.Sprintf("%s = %s", l.Column, l.Positive)
		}
	}
	return fmt.Sprintf("%s = '%s'", l.Column, strings.ReplaceAll(l.Positive, "'", "''"))
}

// historyKey is a column the label table shares with another table of the family and repeats on many rows.
func historyKey(f home.Family, t business.Table) string {
	for _, link := range f.Group.Links {
		if link.From != t.Dataset && link.To != t.Dataset {
			continue
		}
		c, ok := t.Column(link.Column)
		if ok && c.DistinctCount > 0 && c.DistinctCount*2 <= t.Rows && !slices.Contains(t.Key, link.Column) {
			return link.Column
		}
	}
	return ""
}

func (s *Spec) skipped(f home.Family, t business.Table, l business.Label) map[string]bool {
	skip := map[string]bool{l.Column: true, t.Time: true, l.Rule: true}
	for _, k := range t.Key {
		skip[k] = true
	}
	for _, c := range s.Leakage {
		skip[c] = true
	}
	for _, c := range s.History {
		skip[c] = true
	}
	for _, link := range f.Group.Links {
		if link.From == t.Dataset || link.To == t.Dataset {
			skip[link.Column] = true
		}
	}
	return skip
}

// IsIDLike is a key-shaped column: a name ending in id, _index or _key, a party name, or a number with one value per row.
func IsIDLike(c dataset.ColumnProfile, rows int64) bool {
	name := strings.ToLower(c.Name)
	if idName.MatchString(name) || partyName.MatchString(name) || strings.Contains(name, "__h") {
		return true
	}
	return numberType.MatchString(c.Type) && rows > 0 && c.DistinctCount*100 >= rows*99
}

func (s *Spec) pickColumns(f home.Family, t business.Table, l business.Label) {
	skip := s.skipped(f, t, l)
	var rateable []string
	s.Numbers, s.Categories, s.Amounts, s.Distinct = []string{}, []string{}, []string{}, []string{}
	for i := range t.Columns {
		c := &t.Columns[i]
		if skip[c.Name] || business.IsTime(*c) {
			continue
		}
		if s.addColumn(c, t.Rows) {
			rateable = append(rateable, c.Name)
		}
	}
	s.Rule = s.pickRule(l, rateable)
}

// addColumn files one column under its feature roles and says whether a rule may rate the label by its values.
func (s *Spec) addColumn(c *dataset.ColumnProfile, rows int64) bool {
	name := strings.ToLower(c.Name)
	distinct := distinctName.MatchString(name) && s.History != nil
	switch {
	case IsIDLike(*c, rows):
		if distinct {
			s.Distinct = append(s.Distinct, c.Name)
		}
		return c.DistinctCount <= MaxCategories
	case numberType.MatchString(c.Type) && !codeName.MatchString(name):
		s.Numbers = append(s.Numbers, c.Name)
		if amountName.MatchString(name) {
			s.Amounts = append(s.Amounts, c.Name)
		}
		return false
	case c.DistinctCount <= MaxCategories:
		s.Categories = append(s.Categories, c.Name)
		if distinct {
			s.Distinct = append(s.Distinct, c.Name)
		}
		return true
	}
	return false
}

func (s *Spec) pickRule(l business.Label, rateable []string) SpecRule {
	if l.Rule != "" {
		return SpecRule{Kind: RuleFlag, Columns: []string{l.Rule}}
	}
	code := firstMatch(s.Categories, regexp.MustCompile(`^mcc$|merchant.*(code|category)`))
	merchant := firstMatch(s.Distinct, regexp.MustCompile(`merchant`))
	if s.History != nil && len(s.Amounts) > 0 && code != "" && merchant != "" {
		return SpecRule{Kind: RuleCard, Columns: []string{code}, Amount: s.Amounts[0], Code: code, Merchant: merchant}
	}
	return SpecRule{Kind: RuleCategory, Columns: rateable}
}

func firstMatch(names []string, re *regexp.Regexp) string {
	for _, n := range names {
		if re.MatchString(strings.ToLower(n)) {
			return n
		}
	}
	return ""
}

// FeatureCount is the most features the default builder makes from the spec, before the cap of 200.
func (s Spec) FeatureCount() int {
	n := len(s.Numbers) + len(s.Categories) + 2
	if s.History != nil {
		n += 4*(1+3*len(s.Amounts)+len(s.Distinct)) + 1
	}
	return n
}

// Check refuses a spec before any spend: missing columns, a bad grammar, a horizon outside the span, a leak used as a feature.
func (s Spec) Check(t business.Table, spanDays int) string {
	if s.Label.Kind != KindColumn {
		return s.checkEvent(spanDays)
	}
	if reason := s.CheckShape(); reason != "" {
		return reason
	}
	for _, c := range s.columns() {
		if _, ok := t.Column(c); !ok {
			return fmt.Sprintf("column %s is not in %s version %d", c, t.Dataset, t.Version)
		}
	}
	return s.checkConditions(t)
}

// CheckShape is the part of Check that needs no table: the checks the train job's own spec check makes on a column
// outcome, so a recipe that would stop there is refused first, in words. The data block runs it before any spend.
func (s Spec) CheckShape() string {
	if s.Entity.Time == "" {
		return "the table has no time column, so CEAP cannot split the rows by time; a column label needs one"
	}
	if len(s.Entity.Key) == 0 {
		return "the data block names no key column, so CEAP cannot tell which rows belong to one unit; a column label needs one"
	}
	for _, c := range s.columns() {
		if !columnName.MatchString(c) {
			return fmt.Sprintf("%q is not a column name: a column name starts with a letter or _ and holds letters, digits, _ or spaces", c)
		}
	}
	for _, c := range s.Leakage {
		if slices.Contains(s.Numbers, c) || slices.Contains(s.Categories, c) || slices.Contains(s.Amounts, c) || slices.Contains(s.Distinct, c) {
			return fmt.Sprintf("leakage column %s is listed as a feature", c)
		}
	}
	return ""
}

func (s Spec) checkEvent(spanDays int) string {
	switch {
	case s.Label.Kind != KindEvent:
		return fmt.Sprintf("label kind %q is not column or event", s.Label.Kind)
	case s.HorizonDays <= 0:
		return "the horizon must be above 0 days"
	case spanDays > 0 && s.HorizonDays*3 > spanDays:
		return fmt.Sprintf("a %d-day horizon is over a third of the %d days of data", s.HorizonDays, spanDays)
	}
	return "event outcomes are specified in 44 and built with record matching in 39b"
}

func (s Spec) checkConditions(t business.Table) string {
	names := make([]string, 0, len(t.Columns))
	for i := range t.Columns {
		names = append(names, t.Columns[i].Name)
	}
	for _, cond := range []string{s.Label.Condition, s.Population} {
		if cond == "" {
			continue
		}
		if err := check.ValidateRule(cond, names); err != nil {
			return err.Error()
		}
	}
	return ""
}

func (s Spec) columns() []string {
	out := slices.Concat(s.Entity.Key, []string{s.Entity.Time}, s.Numbers, s.Categories, s.Amounts, s.Distinct, s.Rule.Columns)
	for _, c := range s.History {
		out = append(out, c)
	}
	return out
}

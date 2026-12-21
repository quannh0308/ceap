package cube

import (
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

var (
	cardValue = regexp.MustCompile(`(?i)card|credit`)
	cashValue = regexp.MustCompile(`(?i)cash`)
	tipName   = regexp.MustCompile(`(?i)tip`)
	extraName = regexp.MustCompile(`(?i)extra|tax|surcharge`)
	leftName  = regexp.MustCompile(`(?i)churn|cancel|left|leave|end|stop`)
)

// BuildPlan plans the cube of one table version; ok is false when the table has no shape.
func BuildPlan(t business.Table) (Plan, bool) {
	shape := Shape(t)
	if shape == "" {
		return Plan{}, false
	}
	return buildPlan(t, shape), true
}

// LabelPlan plans a table that holds a two-valued outcome, such as subscribers with a churn flag beside their signup
// date, as one row per customer; ok is false when it has no outcome or no key.
func LabelPlan(t business.Table) (Plan, bool) {
	if Shape(t) != "" || label(t) == "" || !snapshotKey(t) {
		return Plan{}, false
	}
	return buildPlan(t, ShapeSnapshot), true
}

func buildPlan(t business.Table, shape string) Plan {
	start, end := times(t)
	cols := clean.FindColumns(t.Columns, start, end)
	if shape == ShapeTrip && cols.Fare == "" && cols.Distance == "" {
		end = ""
		cols = clean.FindColumns(t.Columns, start, end)
	}
	p := Plan{Dataset: t.Dataset, Version: t.Version, Rows: t.Rows, Shape: shape, Rules: clean.Rules(cols, shape)}
	switch shape {
	case ShapeTrip:
		planTrip(&p, t, start, end, cols)
	case ShapeTransaction:
		planTransaction(&p, t, start, cols)
		p.End = end
	case ShapeSnapshot:
		planSnapshot(&p, t, start)
	case ShapeLog:
		planLog(&p, t, start)
	case ShapeMeasure:
		planMeasure(&p, t)
	}
	p.Empty = emptyColumns(t)
	p.ByValue = smallColumns(t, MaxByValue)
	if t.Rows <= MaxWhenRows {
		p.When = whenColumns(t)
	}
	p.Rules = keepReadable(p.Rules, t, p)
	p.Positive = positiveColumns(t, p)
	return p
}

func planTrip(p *Plan, t business.Table, start, end string, cols clean.Columns) {
	p.Time, p.End, p.Amount, p.Distance = start, end, cols.Fare, cols.Distance
	p.Place = find(t, placeName, numericOrText)
	p.Measures = slices.DeleteFunc([]string{cols.Distance, cols.Fare, clean.Duration, clean.Fpm}, func(m string) bool {
		return m == "" || m == clean.Fpm && (cols.Distance == "" || cols.Fare == "") || m == clean.Duration && end == ""
	})
	for _, m := range cols.Money {
		if tipName.MatchString(m) {
			p.Measures = append(p.Measures, m)
		}
	}
	p.Card, p.CardValue, p.CashValue = payment(t)
}

func planTransaction(p *Plan, t business.Table, start string, cols clean.Columns) {
	p.Time, p.TimeKind, p.Amount = start, TimeCalendar, cols.Fare
	if start == "" {
		p.Time, p.TimeKind = find(t, indexName, numeric), TimeIndex
	}
	p.Type = find(t, typeName, func(c dataset.ColumnProfile) bool { return !hidden(t, c) && c.DistinctCount <= 30 })
	p.Measures = []string{cols.Fare}
	if l := label(t); l != "" {
		p.Outcome, p.OutcomeValue = l, positive(t, l)
	}
}

func planSnapshot(p *Plan, t business.Table, start string) {
	p.Tenure = find(t, tenureName, numeric)
	if p.Tenure == "" && start != "" {
		p.Tenure, p.TenureFrom, p.TenureTo = clean.Tenure, start, find(t, leftName, func(c dataset.ColumnProfile) bool { return isTime(c) && c.Name != start })
	}
	l := label(t)
	p.Outcome, p.OutcomeValue = l, positive(t, l)
	p.Measures = append(p.Measures, clean.FindColumns(t.Columns, "", "").Money...)
	for _, s := range smallColumns(t, MaxSegments) {
		if s != l {
			p.Segments = append(p.Segments, s)
		}
	}
}

func planLog(p *Plan, t business.Table, start string) {
	p.Time = start
	p.Level = find(t, levelName, anyColumn)
	p.Template = template(t)
	if text := find(t, eventName, anyColumn); text != p.Template {
		p.TemplateText = text
	}
	p.Source = find(t, sourceName, anyColumn)
	p.Partition = LogPartition
}

func payment(t business.Table) (col, card, cash string) {
	for i := range t.Columns {
		c := t.Columns[i]
		if !paymentName.MatchString(c.Name) {
			continue
		}
		if numeric(c) {
			return c.Name, "1", "2"
		}
		for _, v := range c.TopValues {
			switch {
			case card == "" && cardValue.MatchString(v.Value):
				card = v.Value
			case cash == "" && cashValue.MatchString(v.Value):
				cash = v.Value
			}
		}
		if card != "" {
			return c.Name, card, cash
		}
	}
	return "", "", ""
}

func emptyColumns(t business.Table) []string {
	var out []string
	for i := range t.Columns {
		if c := t.Columns[i]; c.NullCount > 0 && !strings.HasPrefix(c.Name, "_") && len(out) < MaxEmpty {
			out = append(out, c.Name)
		}
	}
	return out
}

// smallColumns are the columns with 2 to 10 values that a dimension may use, fewest values first.
func smallColumns(t business.Table, limit int) []string {
	var cols []dataset.ColumnProfile
	for i := range t.Columns {
		if c := t.Columns[i]; c.DistinctCount >= 2 && c.DistinctCount <= MaxValues && !hidden(t, c) && !isTime(c) {
			cols = append(cols, c)
		}
	}
	slices.SortStableFunc(cols, func(a, b dataset.ColumnProfile) int { return int(a.DistinctCount - b.DistinctCount) })
	out := make([]string, 0, min(limit, len(cols)))
	for i := range cols[:min(limit, len(cols))] {
		out = append(out, cols[i].Name)
	}
	return out
}

// whenColumns are the columns an empty value may follow: numbers first, read as zero or not, then small columns.
func whenColumns(t business.Table) []string {
	var out []string
	for i := range t.Columns {
		if c := t.Columns[i]; numeric(c) && c.DistinctCount > MaxValues && !hidden(t, c) && len(out) < MaxWhenNumbers {
			out = append(out, c.Name)
		}
	}
	for _, s := range smallColumns(t, MaxWhen) {
		if len(out) < MaxWhen {
			out = append(out, s)
		}
	}
	return out
}

// keepReadable drops the rules whose columns the cube cannot read, a derived one included when the plan lacks
// its inputs.
func keepReadable(rules []clean.Rule, t business.Table, p Plan) []clean.Rule {
	derived := map[string]bool{
		clean.Duration: p.Time != "" && p.End != "",
		clean.Speed:    p.Time != "" && p.End != "" && p.Distance != "",
		clean.Fpm:      p.Amount != "" && p.Distance != "",
	}
	var out []clean.Rule
	for _, r := range rules {
		_, ok := t.Column(r.Column)
		if ok || derived[r.Column] {
			out = append(out, r)
		}
	}
	return out
}

// Table is the cube table name of a dataset.
func Table(datasetID string) string { return "ds_" + datasetID + TableSuffix }

// positiveColumns are the money, extra, tax and empty number columns outside the measures, counted above zero by
// month, so a charge that holds only zero before a month reads as a charge that starts then, and a charge by hour
// reads as in force or not at those hours.
func positiveColumns(t business.Table, p Plan) []string {
	var out []string
	for i := range t.Columns {
		c := t.Columns[i]
		money := slices.Contains(clean.FindColumns([]dataset.ColumnProfile{c}, "", "").Money, c.Name)
		if numeric(c) && !hidden(t, c) && !slices.Contains(p.Measures, c.Name) && (money || extraName.MatchString(c.Name) || c.NullCount > 0) && len(out) < MaxPositive {
			out = append(out, c.Name)
		}
	}
	return out
}

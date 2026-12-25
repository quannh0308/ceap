package business

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/contracts/gates"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	// MinLabelShare and MaxLabelShare bound the positive rate of the label a table picks when no pack names one.
	MinLabelShare = 0.0001
	MaxLabelShare = 0.5
)

var (
	outcomeName = regexp.MustCompile(`fraud|default|churn|cancel|return|fail|chargeback`)
	ruleName    = regexp.MustCompile(`flagged|rule`)
	// generatorColumns are columns a data generator sets from the label or its scenario.
	generatorColumns = []string{"scenario", "scenario_id", "episode", "is_probe", "split", "origin"}
	positiveValues   = []string{"1", "true", "y", "yes"}
	negativeValues   = []string{"0", "false", "n", "no"}
)

// Label is a column that reads as an outcome, with its counts, its rule baseline and the columns that give it away.
type Label struct {
	Dataset, Column, Positive string
	Positives, Rows           int64
	// Rule is a source rule flag in the same table, offered as the rule baseline, never as a label or as leakage.
	Rule    string   `json:",omitempty"`
	Others  []string `json:",omitempty"`
	Leakage []Leak   `json:",omitempty"`
}

// Leak is a column refused as a feature of a label, with why.
type Leak struct {
	Dataset, Column, Reason string
}

// Share is the label's positive rate.
func (l Label) Share() float64 {
	if l.Rows == 0 {
		return 0
	}
	return float64(l.Positives) / float64(l.Rows)
}

// Learnable says whether the train step would accept the label's counts, by the train gates the Python train step reads.
func (l Label) Learnable() bool { return l.Unlearnable() == "" }

// Unlearnable is why the train step would refuse the label, in words, or "" when its windows are expected to reach the
// train gates.
func (l Label) Unlearnable() string {
	why := gates.Train.Refusal(l.Positives, l.Rows-l.Positives)
	if why == "" {
		return ""
	}
	return fmt.Sprintf("%s positives of %s rows: %s", gates.Count(l.Positives), gates.Count(l.Rows), why)
}

// FindLabels picks at most one label per table from the profiles: two-value columns whose name reads as an outcome or a pack label role.
func FindLabels(g Group) []Label {
	var out []Label
	for _, t := range g.Tables {
		if l, ok := pickLabel(t, g.Packs); ok {
			l.Leakage = findLeakage(g, t, l)
			out = append(out, l)
		}
	}
	return out
}

type labelCandidate struct {
	column, positive string
	positives        int64
	exact            bool
}

func pickLabel(t Table, active []packs.Pack) (Label, bool) {
	var cands []labelCandidate
	rule := ""
	for i := range t.Columns {
		c := &t.Columns[i]
		positive, n, ok := countPositive(t, c)
		name := packs.Plain(c.Name)
		exact := exactLabelRole(active, name)
		if !ok || !exact && !outcomeName.MatchString(name) && !labelRole(active, name) {
			continue
		}
		if ruleName.MatchString(name) {
			rule = cmp.Or(rule, c.Name)
			continue
		}
		cands = append(cands, labelCandidate{column: c.Name, positive: positive, positives: n, exact: exact})
	}
	if len(cands) == 0 {
		return Label{}, false
	}
	slices.SortStableFunc(cands, func(a, b labelCandidate) int { return cmp.Compare(rank(t, b), rank(t, a)) })
	best := cands[0]
	l := Label{Dataset: t.Dataset, Column: best.column, Positive: best.positive, Positives: best.positives, Rows: t.Rows, Rule: rule}
	for _, c := range cands[1:] {
		l.Others = append(l.Others, c.column)
	}
	return l, true
}

// rank orders candidates: an exact pack label role first, then a positive rate between 0.01% and 50%.
func rank(t Table, c labelCandidate) int {
	out := 0
	if c.exact {
		out += 2
	}
	if share := float64(c.positives) / float64(max(t.Rows, 1)); share >= MinLabelShare && share <= MaxLabelShare {
		out++
	}
	return out
}

// countPositive reads a two-value column's positive value and its count from the profile.
func countPositive(t Table, c *dataset.ColumnProfile) (positive string, n int64, ok bool) {
	if c.DistinctCount != 2 || c.Masked {
		return "", 0, false
	}
	for _, v := range c.TopValues {
		if slices.Contains(positiveValues, strings.ToLower(v.Value)) {
			return v.Value, v.Count, hasNegative(c)
		}
	}
	if c.Mean != nil && c.Min != nil && c.Max != nil && *c.Min == "0" && *c.Max == "1" {
		return "1", int64(math.Round(*c.Mean * float64(t.Rows))), true
	}
	return "", 0, false
}

func hasNegative(c *dataset.ColumnProfile) bool {
	return slices.ContainsFunc(c.TopValues, func(v dataset.TopValue) bool { return slices.Contains(negativeValues, strings.ToLower(v.Value)) })
}

func labelRole(active []packs.Pack, plainName string) bool {
	for ip := range active {
		for ir := range active[ip].Roles {
			if r := &active[ip].Roles[ir]; r.Kind == "flag" && active[ip].Domain() && r.Matches(plainName) {
				return true
			}
		}
	}
	return false
}

// exactLabelRole says whether the name is one of a domain pack label role's own names, such as isfraud.
func exactLabelRole(active []packs.Pack, plainName string) bool {
	for ip := range active {
		for ir := range active[ip].Roles {
			if r := &active[ip].Roles[ir]; r.Kind == "flag" && active[ip].Domain() && slices.Contains(r.Names, plainName) {
				return true
			}
		}
	}
	return false
}

// RefreshLeakage adds to stored labels the columns the current rules find recorded after the event, so a label mined
// before a rule changed learns without them.
func RefreshLeakage(g Group, labels []Label) []Label {
	out := slices.Clone(labels)
	for i := range out {
		l := &out[i]
		t := g.Table(l.Dataset)
		l.Leakage = slices.Clone(l.Leakage)
		for j := range t.Columns {
			c := &t.Columns[j]
			known := slices.ContainsFunc(l.Leakage, func(k Leak) bool { return k.Dataset == t.Dataset && k.Column == c.Name })
			if !known && c.Name != l.Column && c.Name != l.Rule && afterEvent.MatchString(c.Name) {
				l.Leakage = append(l.Leakage, Leak{Dataset: t.Dataset, Column: c.Name, Reason: afterEventReason})
			}
		}
	}
	return out
}

const afterEventReason = "recorded after the event, so it gives the label away"

// afterEvent names a column recorded after the event a label is about, such as the balance after a transfer.
var afterEvent = regexp.MustCompile(`(?i)^(new|post|after|closing)_?bal|bal(ance)?_?(after|new|post)$|^error_?bal`)

func findLeakage(g Group, t Table, l Label) []Leak {
	var out []Leak
	for i := range t.Columns {
		c := &t.Columns[i]
		switch {
		case c.Name == l.Column || c.Name == l.Rule:
		case slices.Contains(generatorColumns, c.Name):
			out = append(out, Leak{Dataset: t.Dataset, Column: c.Name, Reason: "set by the data generator from the label or its scenario"})
		case isCopy(t, c, l):
			out = append(out, Leak{Dataset: t.Dataset, Column: c.Name, Reason: "a copy of " + l.Column})
		case afterEvent.MatchString(c.Name):
			out = append(out, Leak{Dataset: t.Dataset, Column: c.Name, Reason: afterEventReason})
		}
	}
	for _, other := range g.Tables {
		if other.Dataset != t.Dataset && sharesGenerator(other, t) {
			out = append(out, episodeLeaks(other, t)...)
		}
	}
	return out
}

func isCopy(t Table, c *dataset.ColumnProfile, l Label) bool {
	_, n, ok := countPositive(t, c)
	return ok && n == l.Positives && !ruleName.MatchString(packs.Plain(c.Name))
}

// sharesGenerator says whether a linked table joins the label's table on a generator column, as card_episodes joins card_history on episode.
func sharesGenerator(other, t Table) bool {
	return slices.ContainsFunc(generatorColumns, func(name string) bool {
		_, inOther := other.Column(name)
		_, inTable := t.Column(name)
		return inOther && inTable
	})
}

func episodeLeaks(other, t Table) []Leak {
	var out []Leak
	for i := range other.Columns {
		name := other.Columns[i].Name
		if _, shared := t.Column(name); shared && !slices.Contains(generatorColumns, name) {
			continue
		}
		out = append(out, Leak{Dataset: other.Dataset, Column: name, Reason: "describes the scripted episode behind the label"})
	}
	return out
}

// Package clean names the impossible and implausible rows of a table as rules stored as data. Every query CEAP
// generates over a table inlines the rules as WHERE predicates; there is no view.
package clean

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	KindError    = "error"
	KindReversal = "reversal"
	KindDrop     = "drop"
	KindRefund   = "refund"

	Duration = "_duration"
	Speed    = "_speed"
	Fpm      = "_fpm"
	Tenure   = "_tenure"

	MaxDaySeconds  = 86400
	MinTripSeconds = 60
	MaxTripSeconds = 3 * 3600
	MaxTripMiles   = 100
	MinTripMiles   = 0.1
	MaxTripMoney   = 500
	MinTripFare    = 2.5
	MaxSpeedMph    = 80
)

var (
	distanceName = regexp.MustCompile(`(?i)distance|miles|_km$`)
	durationName = regexp.MustCompile(`(?i)duration|_seconds$|_secs$|_s$`)
	moneyName    = regexp.MustCompile(`(?i)amount|fare|price|tip|charge|fee|cost|spend|revenue`)
	balanceName  = regexp.MustCompile(`(?i)balance|_bal$`)
	tipName      = regexp.MustCompile(`(?i)tip|gratuity`)
	fareName     = regexp.MustCompile(`(?i)fare`)
	codeValue    = regexp.MustCompile(`(?i)void|refund|dispute|revers|chargeback|no charge`)
	// tlcPaymentCodes are the reversal codes of the public taxi trip records: 3 no charge, 4 dispute.
	tlcPaymentCodes = []string{"3", "4"}
)

// Rule is one named group of rows that fail a plain bound; Unless names codes that turn an error into a reversal.
type Rule struct {
	Name         string   `json:"name"`
	Kind         string   `json:"kind"`
	Column       string   `json:"column"`
	Op           string   `json:"op"`
	Value        float64  `json:"value"`
	Unless       string   `json:"unless,omitempty"`
	UnlessValues []string `json:"unlessValues,omitempty"`
}

// Columns are the column roles the rules read.
type Columns struct {
	Start, End, Distance, Fare, Code string
	CodeValues                       []string
	Money, Durations                 []string
}

func numeric(c dataset.ColumnProfile) bool {
	t := strings.ToLower(c.Type)
	return strings.Contains(t, "int") || strings.Contains(t, "double") || strings.Contains(t, "float") || strings.Contains(t, "decimal")
}

// FindColumns reads the roles the rules need from column names and types.
func FindColumns(cols []dataset.ColumnProfile, start, end string) Columns {
	out := Columns{Start: start, End: end}
	for i := range cols {
		c := &cols[i]
		name := c.Name
		if !numeric(*c) || c.Masked || strings.HasSuffix(strings.ToLower(name), "_id") {
			continue
		}
		switch {
		case distanceName.MatchString(name) && out.Distance == "":
			out.Distance = name
		case durationName.MatchString(name):
			out.Durations = append(out.Durations, name)
		case moneyName.MatchString(name) && !balanceName.MatchString(name):
			out.Money = append(out.Money, name)
			if fareName.MatchString(name) && out.Fare == "" {
				out.Fare = name
			}
		}
	}
	if out.Fare == "" && len(out.Money) > 0 {
		out.Fare = out.Money[0]
	}
	out.Code, out.CodeValues = findCodes(cols)
	return out
}

// findCodes is the column whose values mark a void, refund or dispute, with those values.
func findCodes(cols []dataset.ColumnProfile) (column string, codes []string) {
	for i := range cols {
		c := &cols[i]
		var values []string
		for _, v := range c.TopValues {
			if codeValue.MatchString(v.Value) {
				values = append(values, v.Value)
			}
		}
		if len(values) > 0 {
			return c.Name, values
		}
		if strings.EqualFold(c.Name, "payment_type") && numeric(*c) {
			return c.Name, slices.Clone(tlcPaymentCodes)
		}
	}
	return "", nil
}

// Trip is whether a table reads as trips: a start, an end and a distance.
func (c Columns) Trip() bool { return c.Start != "" && c.End != "" && c.Distance != "" }

// Rules are the bounds for a table of this shape. A balance is signed and has no rule.
func Rules(c Columns, shape string) []Rule {
	var out []Rule
	if c.Start != "" && c.End != "" {
		long := "duration over 24 hours"
		if shape == "trip" {
			long = "ride over 24 hours"
		}
		out = append(out, Rule{Name: "negative duration", Kind: KindError, Column: Duration, Op: "<", Value: 0},
			Rule{Name: long, Kind: KindError, Column: Duration, Op: ">", Value: MaxDaySeconds})
	}
	for _, d := range c.Durations {
		out = append(out, Rule{Name: "negative " + words(d), Kind: KindError, Column: d, Op: "<", Value: 0},
			Rule{Name: words(d) + " over 24 hours", Kind: KindError, Column: d, Op: ">", Value: MaxDaySeconds})
	}
	if c.Distance != "" {
		out = append(out, Rule{Name: "negative " + words(c.Distance), Kind: KindError, Column: c.Distance, Op: "<", Value: 0})
	}
	out = append(out, moneyRules(c, shape)...)
	if shape == "trip" && c.Trip() {
		out = append(out, tripRules(c)...)
	}
	return out
}

// moneyRules makes a negative amount an error, or a reversal when the row carries a void, refund or dispute code. A
// transaction table with no such code reads a negative amount as a likely refund: kept out of the story, not impossible.
// shortcut: on trips the rules read the fare and the tip only, where the 500 cap is a known bound; other charges
// such as tolls get a cap when a pack names one.
func moneyRules(c Columns, shape string) []Rule {
	var out []Rule
	for _, m := range c.Money {
		if shape == "trip" && m != c.Fare && !tipName.MatchString(m) {
			continue
		}
		neg := Rule{Name: "negative " + words(m) + " with no reversal code", Kind: KindError, Column: m, Op: "<", Value: 0}
		switch {
		case c.Code == "" && shape == "transaction":
			neg = Rule{Name: "negative " + words(m) + ", likely a refund or reversal", Kind: KindRefund, Column: m, Op: "<", Value: 0}
		case c.Code == "":
			neg.Name = "negative " + words(m)
		default:
			neg.Unless, neg.UnlessValues = c.Code, c.CodeValues
			out = append(out, Rule{Name: "reversal of " + words(m), Kind: KindReversal, Column: m, Op: "<", Value: 0, Unless: c.Code, UnlessValues: c.CodeValues})
		}
		out = append(out, neg)
		if shape == "trip" {
			out = append(out, Rule{Name: words(m) + " over 500", Kind: KindError, Column: m, Op: ">", Value: MaxTripMoney})
		}
	}
	return out
}

func tripRules(c Columns) []Rule {
	out := []Rule{
		{Name: words(c.Distance) + " over 100 miles", Kind: KindError, Column: c.Distance, Op: ">", Value: MaxTripMiles},
		{Name: "ride under 1 minute", Kind: KindDrop, Column: Duration, Op: "<", Value: MinTripSeconds},
		{Name: "ride over 3 hours", Kind: KindDrop, Column: Duration, Op: ">", Value: MaxTripSeconds},
		{Name: words(c.Distance) + " under 0.1 miles", Kind: KindDrop, Column: c.Distance, Op: "<", Value: MinTripMiles},
		{Name: "speed over 80 mph", Kind: KindDrop, Column: Speed, Op: ">", Value: MaxSpeedMph},
	}
	if c.Fare != "" {
		out = append(out, Rule{Name: words(c.Fare) + " under 2.50", Kind: KindDrop, Column: c.Fare, Op: "<", Value: MinTripFare})
	}
	return out
}

func words(col string) string { return strings.ReplaceAll(col, "_", " ") }

func quote(col string) string { return `"` + strings.ReplaceAll(col, `"`, `""`) + `"` }

// Derived are the Athena expressions of the derived columns a rule may read.
type Derived struct {
	Start, End, Distance, Fare string
}

func (d Derived) expr(col string) string {
	dur := fmt.Sprintf("CAST(date_diff('second', %s, %s) AS double)", quote(d.Start), quote(d.End))
	switch col {
	case Duration:
		return dur
	case Speed:
		return fmt.Sprintf("(%s * 3600.0 / NULLIF(%s, 0))", quote(d.Distance), dur)
	case Fpm:
		return fmt.Sprintf("(%s / NULLIF(%s, 0))", quote(d.Fare), quote(d.Distance))
	}
	return "CAST(" + quote(col) + " AS double)"
}

// SQL is the rule as an Athena predicate that holds on the rows it names.
func (r Rule) SQL(d Derived) string {
	hit := fmt.Sprintf("%s %s %s", d.expr(r.Column), r.Op, strconv.FormatFloat(r.Value, 'f', -1, 64))
	if r.Unless == "" {
		return hit
	}
	codes := make([]string, 0, len(r.UnlessValues))
	for _, v := range r.UnlessValues {
		codes = append(codes, "'"+strings.ReplaceAll(v, "'", "''")+"'")
	}
	in := fmt.Sprintf("CAST(%s AS varchar) IN (%s)", quote(r.Unless), strings.Join(codes, ", "))
	if r.Kind == KindReversal {
		return hit + " AND " + in
	}
	return fmt.Sprintf("%s AND (%s IS NULL OR NOT %s)", hit, quote(r.Unless), in)
}

// Keep is the WHERE predicate that keeps the clean rows: no rule holds.
func Keep(rules []Rule, d Derived) string {
	if len(rules) == 0 {
		return "TRUE"
	}
	parts := make([]string, 0, len(rules))
	for _, r := range rules {
		parts = append(parts, "coalesce("+r.SQL(d)+", false)")
	}
	return "NOT (" + strings.Join(parts, " OR ") + ")"
}

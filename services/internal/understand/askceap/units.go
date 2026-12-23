package askceap

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
)

// timeUnits are the time cuts a count of times can name, by their singular word.
var timeUnits = []string{"hour", "day", "month", "year"}

// plainRowCount says whether a measure counts the rows of its table, not the distinct values of a column or a label.
func (c *Checked) plainRowCount(m Measure) bool {
	if c.Table.Cube {
		return m.Measure == "rows" || m.Measure == "clean_rows"
	}
	return m.Measure == "count" && m.Column == ""
}

var countAsk = regexp.MustCompile(`\b(?:how many|number of|count of|count the|total of|total number of)\s+([^?.,;:]+)`)

// askedStops end the phrase a question counts: "how many orders were cancelled" counts orders.
var askedStops = []string{"in", "on", "at", "of", "for", "from", "by", "with", "that", "who", "which", "where", "were", "was", "are", "is",
	"did", "do", "does", "had", "have", "has", "per", "each", "during", "since", "before", "after", "there"}

// askedNoun is the thing a question counts: the first plural word of the phrase after "how many" and the like, before
// a word that ends it, that names no value of the table. "How many people rode taxis" counts people, and "how many
// airport zones" counts zones.
func (c *Checked) askedNoun(low string) string {
	m := countAsk.FindStringSubmatch(low)
	if m == nil {
		return ""
	}
	values := c.valueWords()
	for _, w := range valueWord.FindAllString(m[1], -1) {
		if slices.Contains(askedStops, w) {
			return ""
		}
		if (singular(w) != w || slices.Contains(peopleNames, w)) && !values[singular(w)] {
			return w
		}
	}
	return ""
}

// valueWords are the singular words of every value the table's columns hold, rare ones included.
func (c *Checked) valueWords() map[string]bool {
	out := map[string]bool{}
	for _, col := range c.Table.Columns {
		for _, v := range slices.Concat(col.Values, c.Table.Rare[col.Name]) {
			for _, w := range valueWord.FindAllString(strings.ToLower(v), -1) {
				out[singular(w)] = true
			}
		}
	}
	return out
}

// countUnit is the question's word a row count is named for, when one row of the table is not one of it: "days" on a
// table whose rows are station readings, or "items" on a table whose rows are order lines. A noun that is a word of the
// table's noun, of one of its columns or of a value the plan filters on is the table's own.
func (c *Checked) countUnit(low string, m Measure) (string, bool) {
	if !c.plainRowCount(m) {
		return "", false
	}
	noun, _ := countedThing(m.Name)
	named := noun != "" && !slices.Contains(genericCounts, m.Name)
	if asked := c.askedNoun(low); asked != "" && !c.ownNoun(low, asked) && (isTimeUnit(asked) || c.hasCounter() || named && !c.ownNoun(low, noun)) {
		return asked, true
	}
	if !named {
		return "", false
	}
	return noun, !c.ownNoun(low, noun)
}

// hasCounter says whether a base table holds a whole-number column that may count things a row holds several of, such
// as a quantity or a passenger count: not a key, a time, a flag or a series' readings. On such a table a row count of
// another thing than its noun goes back to the model once, whatever the plan names it.
func (c *Checked) hasCounter() bool {
	return !c.Table.Cube && slices.ContainsFunc(c.Table.Columns, func(col Column) bool {
		t := strings.ToLower(col.Type)
		return strings.Contains(t, "int") && !col.Hidden && !col.Time && !col.Flag() && !idSuffix.MatchString(col.Name) && col.Name != c.Table.Reading
	})
}

// renameMeasure names a measure anew, and the orders that named it too, so the SQL orders by a column it selects.
func (c *Checked) renameMeasure(from, to string) {
	c.Plan.Order = slices.Clone(c.Plan.Order)
	for i := range c.Plan.Order {
		if c.Plan.Order[i].Column == from {
			c.Plan.Order[i].Column = to
		}
	}
	for i := range c.Plan.Measures {
		if c.Plan.Measures[i].Name == from {
			c.Plan.Measures[i].Name = to
		}
	}
}

func isTimeUnit(w string) bool { return slices.Contains(timeUnits, singular(w)) }

// ownNoun says whether a counted noun is what one row of the table is, or a word the table's own columns and values
// hold: a row count may be named for it. A time cut counts rows only on a table whose noun is that time.
func (c *Checked) ownNoun(low, noun string) bool {
	if w := strings.Fields(noun); len(w) == 1 && slices.Contains(timeUnits, singular(w[0])) {
		day := singular(w[0])
		return !namesWord(low, day) || slices.Contains(strings.Fields(strings.ToLower(c.rowNoun())), w[0]) ||
			slices.Contains(strings.Fields(strings.ToLower(c.Table.Noun)), day)
	}
	own := c.ownWords()
	people := slices.ContainsFunc(strings.Fields(strings.ToLower(c.rowNoun())), func(w string) bool { return slices.Contains(peopleNames, w) }) || c.Table.People != ""
	for _, w := range strings.Fields(noun) {
		s := singular(w)
		if own[s] || !namesWord(low, s) || people && slices.Contains(peopleNames, w) {
			return true
		}
	}
	return false
}

// ownWords are the singular words a row count of the table may be named for: its noun's, its columns' names and
// words, its label's and the values its plan filters on. A number column's words are not, since a column such as a
// passenger count counts its noun: passengers are its sum, not the rows.
func (c *Checked) ownWords() map[string]bool {
	texts := []string{c.Table.Noun, c.Table.Outcome, c.Table.Label, c.Table.People}
	for _, col := range c.Table.Columns {
		if !col.Number() || col.Time || col.Flag() || idSuffix.MatchString(col.Name) {
			texts = append(texts, col.Name, col.Words)
		}
	}
	for _, f := range c.Plan.Filters {
		for _, v := range filterValues(f) {
			texts = append(texts, v)
			texts = append(texts, codeWords[strings.ToUpper(strings.TrimSpace(v))]...)
			texts = append(texts, everydayWords[strings.ToLower(strings.TrimSpace(v))]...)
		}
	}
	out := map[string]bool{}
	for _, t := range texts {
		for _, w := range valueWord.FindAllString(strings.ToLower(strings.ReplaceAll(t, "_", " ")), -1) {
			out[singular(w)] = true
		}
	}
	return out
}

// timeColumn is the base-table column a count of times cuts: the time column a filter reads, else the table's own
// time, else its one time column.
func (c *Checked) timeColumn() string {
	for _, f := range c.Plan.Filters {
		if _, col, ok := timeCut(f.Column); ok {
			return col
		}
		if col, ok := c.Table.Column(f.Column); ok && col.Time {
			return col.Name
		}
	}
	if c.Table.MainTime != "" {
		return c.Table.MainTime
	}
	var times []string
	for _, col := range c.Table.Columns {
		if col.Time && !col.Hidden {
			times = append(times, col.Name)
		}
	}
	if len(times) == 1 {
		return times[0]
	}
	return ""
}

// checkCountUnit reads a row count named for a time cut, such as days, as the count of distinct days of the table's
// time column when one row of the table is not one day, and refuses a row count named for another thing one row is
// not, such as items on order lines: the answer would call order lines items. A plan that comes after such a refusal
// and still counts rows is named for the table's noun, so its answer says what it counted.
func (c *Checked) checkCountUnit(text string) error {
	low := strings.ToLower(text)
	for i := range c.Plan.Measures {
		m := &c.Plan.Measures[i]
		unit, ok := c.countUnit(low, *m)
		if !ok {
			continue
		}
		cut := singular(strings.Fields(unit)[len(strings.Fields(unit))-1])
		col := c.timeColumn()
		if slices.Contains(timeUnits, cut) && !c.Table.Cube && col != "" && len(c.Plan.Groups) == 0 {
			slog.Info("plan check: count unit", "asked", unit, "rows", c.rowNoun(), "fold", cut+":"+col)
			m.Measure, m.Column = KindDistinct+":"+cut+":"+col, ""
			continue
		}
		slog.Info("plan check: count unit", "asked", unit, "rows", c.rowNoun(), "table", c.Table.Name, "again", c.unitSeen)
		if c.unitSeen {
			c.renameMeasure(m.Name, strings.ReplaceAll(c.rowNoun(), " ", "_"))
			c.unitLine = fmt.Sprintf("This counts %s, not %s: one row of this data is one %s, and CEAP found no column that counts %s.", c.rowNoun(), unit, singularNoun(c.rowNoun()), unit)
			continue
		}
		if slices.Contains(timeUnits, cut) {
			return &Refusal{Unit: true, UnitNoun: unit, Reason: fmt.Sprintf("the plan counts the rows of %s as %s, but one row is one %s, not one %s; "+
				"count the distinct %ss of the time column on the base table: {\"name\":%q,\"measure\":\"distinct:%s:<time column>\"}, with no groups",
				c.Table.Name, unit, singularNoun(c.rowNoun()), cut, cut, unit, cut)}
		}
		return &Refusal{Unit: true, UnitNoun: unit, Reason: fmt.Sprintf("the plan counts the rows of %s as %s, but one row is one %s, not one %s. "+
			"If one %s is one %s, keep this plan and name the measure %s. Else count what holds the %s: the distinct values of the column or "+
			"time cut that holds them, or the sum of the number column that counts them when one row holds several", c.Table.Name, unit,
			singularNoun(c.rowNoun()), singularNoun(unit), singularNoun(c.rowNoun()), singularNoun(unit), strings.ReplaceAll(c.rowNoun(), " ", "_"), unit)}
	}
	return nil
}

func singularNoun(noun string) string {
	i := strings.LastIndex(noun, " ")
	return noun[:i+1] + singular(noun[i+1:])
}

// unitNote is the line an answer shows when CEAP's check refused a first plan that counted the table's rows as the
// question's unit and the next plan counts the unit another way.
func unitNote(first *Plan, noun string, c *Checked) string {
	if first == nil || len(first.Measures) == 0 || len(c.Plan.Measures) == 0 || first.Measures[0].Measure == c.Plan.Measures[0].Measure {
		return ""
	}
	return fmt.Sprintf("CEAP's check refused a first plan that counted %s as %s; this answer is %s.", c.rowNoun(), noun, c.oneMeasureWords(c.Plan.Measures[0]))
}

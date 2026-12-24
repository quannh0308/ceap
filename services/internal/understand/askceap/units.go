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

var countAsk = regexp.MustCompile(`\b(?:how many|number of|count of|count the|total number of|total of|total)\s+([^?.,;:]+)`)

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
	if asked := c.askedNoun(low); asked != "" && !c.ownNoun(low, asked) && (isTimeUnit(asked) || c.countsAsked() || named && !c.ownNoun(low, noun)) {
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
	return len(c.counters()) > 0
}

// counters are the whole-number columns of the plan's base table, or of a cube's base table, that may count things a
// row holds several of.
func (c *Checked) counters() []string {
	t := c.Table
	if t.Cube {
		t = c.base
	}
	if t == nil {
		return nil
	}
	var out []string
	for _, col := range t.Columns {
		if typ := strings.ToLower(col.Type); strings.Contains(typ, "int") && !col.Hidden && !col.Time && !col.Flag() && !idSuffix.MatchString(col.Name) &&
			col.Name != t.Reading && !isTimeUnit(t.Units[col.Name]) {
			out = append(out, col.Name)
		}
	}
	return out
}

// countsAsked says whether the table may count the asked thing another way than its rows: a table, or a cube's base
// table, with a counter column. A cube plan goes back to the model once; if it stays, its answer says what it counts.
func (c *Checked) countsAsked() bool {
	if !c.Table.Cube {
		return c.hasCounter()
	}
	return c.base != nil && len(c.counters()) > 0
}

// counterNames says whether a counter column of the plan's base table names the asked thing by its name, words or
// stored meaning, or the thing is people: such a thing is counted by that column, never by the rows.
func (c *Checked) counterNames(asked string) bool {
	t := c.Table
	if t.Cube {
		t = c.base
	}
	if t == nil || slices.Contains(peopleNames, asked) {
		return true
	}
	for _, name := range c.counters() {
		col, _ := t.Column(name)
		if wordSet(words(col.Name) + " " + col.Words + " " + countedInMeaning(col.Means))[singular(asked)] {
			return true
		}
	}
	return false
}

var meaningCounts = regexp.MustCompile(`(?i)\b(?:number|count|amount|quantity|total) of (?:the )?([\pL]+)|\bhow many ([\pL]+)`)

// countedInMeaning are the things a column's stored meaning says it counts: passengers in "the number of passengers in
// the ride", not the ride.
func countedInMeaning(meaning string) string {
	var out []string
	for _, m := range meaningCounts.FindAllStringSubmatch(meaning, -1) {
		out = append(out, m[1]+m[2])
	}
	return strings.Join(out, " ")
}

// timeUnitColumn is a whole-number base-table column whose values are one time unit each, such as a step that is one
// hour: a count of those times counts its distinct values when the table has no time column to cut.
func (c *Checked) timeUnitColumn(cut string) string {
	if c.Table.Cube {
		return ""
	}
	for _, col := range c.Table.Columns {
		if !col.Hidden && !col.Time && singular(c.Table.Units[col.Name]) == cut && strings.Contains(strings.ToLower(col.Type), "int") {
			return col.Name
		}
	}
	return ""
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

// ownWords are the singular words a row count of the table may be named for: its noun's head word, the names and words
// of its columns that are no countable thing or hold one value per row, its label's and the values its plan filters
// on. A number column's words are not, since a column such as a passenger count counts its noun: passengers are its
// sum, not the rows. A column such as a borough, whose values repeat over the rows, counts its distinct values instead.
func (c *Checked) ownWords() map[string]bool {
	texts := []string{headNoun(c.Table.Noun), c.Table.Outcome, c.Table.Label, c.Table.People}
	keys := countOnly(c.Table)
	for _, col := range c.Table.Columns {
		if c.Table.countable(col, keys) && !c.Table.nearUnique(col) {
			continue
		}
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

// foldTimeUnit reads a row count named for a time cut as the distinct times of the table's time column, or of a
// whole-number column whose values are that time unit when the table has no time column.
func (c *Checked) foldTimeUnit(m *Measure, unit, cut string) bool {
	col := c.timeColumn()
	if len(c.Plan.Groups) > 0 || c.Table.Cube {
		return false
	}
	if slices.Contains(timeUnits, cut) && col != "" {
		slog.Info("plan check: count unit", "asked", unit, "rows", c.rowNoun(), "fold", cut+":"+col)
		m.Measure, m.Column = KindDistinct+":"+cut+":"+col, ""
		return true
	}
	if counted := c.timeUnitColumn(cut); counted != "" && col == "" {
		slog.Info("plan check: count unit", "asked", unit, "rows", c.rowNoun(), "fold", counted)
		m.Measure, m.Column = KindDistinct+":"+counted, ""
		c.Notes = append(c.Notes, fmt.Sprintf("CEAP counted the distinct values of %s, since one value of it is one %s.", words(counted), cut))
		return true
	}
	return false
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
		if c.foldTimeUnit(m, unit, cut) {
			continue
		}
		slog.Info("plan check: count unit", "asked", unit, "rows", c.rowNoun(), "table", c.Table.Name, "again", c.unitSeen)
		if c.modelKept && m.Name == strings.ReplaceAll(c.rowNoun(), " ", "_") && !slices.Contains(timeUnits, cut) && !c.counterNames(unit) {
			c.Notes = append(c.Notes, fmt.Sprintf("CEAP read %s as %s: asked again, the plan kept one row as one of them, and no column counts %s.", unit, c.rowNoun(), unit))
			continue
		}
		if c.unitSeen && c.countsAsked() && c.counterNames(unit) {
			// A counter column may count the asked thing, so a row count with "no column counts it" would be false.
			return &Refusal{Unit: true, UnitNoun: unit, Reason: fmt.Sprintf("the plan counts the rows of %s as %s, but a counter column may count %s: %s",
				c.Table.Name, unit, unit, strings.Join(c.counters(), ", "))}
		}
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
			"time cut that holds them, or the sum of the number column that counts them when one row holds several%s", c.Table.Name, unit,
			singularNoun(c.rowNoun()), singularNoun(unit), singularNoun(c.rowNoun()), singularNoun(unit), strings.ReplaceAll(c.rowNoun(), " ", "_"), unit, c.baseHint())}
	}
	return nil
}

// baseHint tells the model where a cube's missing count lives: the base table and its counter columns.
func (c *Checked) baseHint() string {
	if !c.Table.Cube || c.base == nil {
		return ""
	}
	return fmt.Sprintf(". The cube keeps sums of %s only; for another counter, such as %s, or a distinct count, plan on the base table %s",
		strings.Join(c.Table.Measures, ", "), strings.Join(c.counters(), " or "), c.base.Name)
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

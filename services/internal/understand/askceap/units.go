package askceap

import (
	"fmt"
	"log/slog"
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

// countUnit is the question's word a row count is named for, when one row of the table is not one of it: "days" on a
// table whose rows are station readings, or "items" on a table whose rows are order lines. A noun that is a word of the
// table's noun, of one of its columns or of a value the plan filters on is the table's own.
func (c *Checked) countUnit(low string, m Measure) (string, bool) {
	noun, _ := countedThing(m.Name)
	if noun == "" || slices.Contains(genericCounts, m.Name) || !c.plainRowCount(m) {
		return "", false
	}
	if w := strings.Fields(noun); len(w) == 1 && slices.Contains(timeUnits, singular(w[0])) {
		day := singular(w[0])
		return noun, namesWord(low, day) && !slices.Contains(strings.Fields(strings.ToLower(c.rowNoun())), w[0]) &&
			!slices.Contains(strings.Fields(strings.ToLower(c.Table.Noun)), day)
	}
	own := c.ownWords()
	people := slices.Contains(peopleNames, strings.ToLower(c.rowNoun())) || c.Table.People != ""
	for _, w := range strings.Fields(noun) {
		s := singular(w)
		if own[s] || !namesWord(low, s) || people && slices.Contains(peopleNames, w) {
			return "", false
		}
	}
	return noun, true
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
			m.Name = strings.ReplaceAll(c.rowNoun(), " ", "_")
			continue
		}
		if slices.Contains(timeUnits, cut) {
			return &Refusal{Unit: true, Reason: fmt.Sprintf("the plan counts the rows of %s as %s, but one row is one %s, not one %s; "+
				"count the distinct %ss of the time column on the base table: {\"name\":%q,\"measure\":\"distinct:%s:<time column>\"}, with no groups",
				c.Table.Name, unit, singularNoun(c.rowNoun()), cut, cut, unit, cut)}
		}
		return &Refusal{Unit: true, Reason: fmt.Sprintf("the plan counts the rows of %s as %s, but one row is one %s, not one %s. "+
			"If the question counts %s, name the measure %s. Else count what holds the %s: the distinct values of the column or "+
			"time cut that holds them, or the sum of the number column that counts them when one row holds several", c.Table.Name, unit,
			singularNoun(c.rowNoun()), singularNoun(unit), c.rowNoun(), strings.ReplaceAll(c.rowNoun(), " ", "_"), unit)}
	}
	return nil
}

func singularNoun(noun string) string {
	i := strings.LastIndex(noun, " ")
	return noun[:i+1] + singular(noun[i+1:])
}

// unitNote is the line an answer shows when CEAP's check refused a first plan that counted the table's rows as the
// question's unit and the next plan counts the unit another way.
func unitNote(first *Plan, c *Checked) string {
	if first == nil || len(first.Measures) == 0 || len(c.Plan.Measures) == 0 || first.Measures[0].Measure == c.Plan.Measures[0].Measure {
		return ""
	}
	return fmt.Sprintf("CEAP's check refused a first plan that counted %s as %s; this answer counts %s.", c.rowNoun(), words(first.Measures[0].Name), c.oneMeasureWords(c.Plan.Measures[0]))
}

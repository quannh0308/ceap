package askceap

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
)

// nearUniqueShare is the share of a table's rows a column's distinct values must reach for one row to be one of them:
// a zone name on a table of zones, not a borough.
const nearUniqueShare = 0.9

// stemLength is how many first letters two words share to read as one word: dispatched and dispatching.
const stemLength = 5

// nounColumns are the columns whose values are the thing a question counts: a column named for it, such as borough for
// boroughs or dispatching_base_num for bases, or the place column whose noun it is. A time, a flag, the people column,
// a counter (a number column that is no key) and a hidden column that is no countable key are not.
func (t *Table) nounColumns(noun string) []Column {
	keys := countOnly(t)
	var out []Column
	for _, col := range t.Columns {
		if !t.countable(col, keys) {
			continue
		}
		if slices.Contains(t.columnWordsOf(col), noun) {
			out = append(out, col)
		}
	}
	return out
}

func (t *Table) countable(col Column, keys []Column) bool {
	switch {
	case col.Time, col.Flag(), col.Name == t.People, strings.HasPrefix(col.Name, "_"), strings.HasSuffix(col.Name, "__h"):
		return false
	case col.Hidden && !slices.ContainsFunc(keys, func(k Column) bool { return k.Name == col.Name }):
		return false
	case col.Number() && !idSuffix.MatchString(col.Name) && col.Name != t.Place:
		return false
	}
	return true
}

// columnWordsOf are the singular words that name what a column's values are: its name's and its words' words without
// the id and count words, and its place noun.
func (t *Table) columnWordsOf(col Column) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(col.Name+" "+col.Words), func(r rune) bool { return r == '_' || r == ' ' || r == '(' || r == ')' }) {
		if !keyWord(w) {
			out = append(out, singular(w))
		}
	}
	if col.Name == t.Place && t.PlaceNoun != "" {
		out = append(out, singular(t.PlaceNoun))
	}
	return out
}

// nearUnique says whether one row of the table is one value of the column: a count of its rows counts them.
func (t *Table) nearUnique(col Column) bool {
	return t.Rows > 0 && float64(col.Distinct) >= nearUniqueShare*float64(t.Rows)
}

// headNoun is the last word of a noun, what it names: a sensor reading is a reading, not a sensor.
func headNoun(noun string) string {
	f := strings.Fields(noun)
	if len(f) == 0 {
		return ""
	}
	return f[len(f)-1]
}

// tableWord says whether a noun is what one row of the table is, or a word of its label or outcome.
func (c *Checked) tableWord(noun string) bool {
	for _, text := range []string{headNoun(c.Table.Noun), c.Table.Outcome, c.Table.Label} {
		for _, w := range valueWord.FindAllString(strings.ToLower(words(text)), -1) {
			if singular(w) == noun {
				return true
			}
		}
	}
	return false
}

// foldColumnNoun reads a count of a thing a column holds as the count of that column's distinct values: "how many
// boroughs" on a table of zones counts 8 boroughs, not 265 zones. The thing is the question's counted noun, and the
// column is one named for it whose values repeat over the rows; a column with one value per row means one row is one of
// them, so its rows are counted. Several such columns go back to the model once to pick one; a cube, which keeps no
// distinct values, goes back once to its base table.
func (c *Checked) foldColumnNoun(text string) error {
	low := strings.ToLower(text)
	asked, table, cols := c.nounAsked(low)
	if len(cols) == 0 {
		return nil
	}
	c.dropNounGroups(cols)
	for i := range c.Plan.Measures {
		m := &c.Plan.Measures[i]
		if !c.countsRowsOf(*m, cols) || slices.ContainsFunc(cols, func(col Column) bool { return slices.Contains(c.Plan.Groups, col.Name) }) {
			continue
		}
		if c.Table.Cube {
			return c.refuseCubeNoun(asked, table, cols)
		}
		col, err := c.pickNounColumn(low, asked, cols, m.Name)
		if err != nil {
			return err
		}
		slog.Info("plan check: column noun", "asked", asked, "rows", c.rowNoun(), "column", col.Name, "values", col.Distinct)
		m.Measure, m.Column = KindDistinct+":"+col.Name, ""
		c.Notes = append(c.Notes, fmt.Sprintf("CEAP counted the distinct values of %s: one row of this data is one %s, not one %s.",
			words(col.Name), singularNoun(c.rowNoun()), singular(asked)))
	}
	return nil
}

// dropNounGroups drops a group by a column the counted noun names, from a plan that does not rank its groups: "how many
// hosts" is one count of hosts, not each host's rows, and its blank host would read "0 hosts with no value for host".
func (c *Checked) dropNounGroups(cols []Column) {
	if c.ranked() {
		return
	}
	c.Plan.Groups = slices.DeleteFunc(slices.Clone(c.Plan.Groups), func(g string) bool {
		return slices.ContainsFunc(cols, func(col Column) bool { return col.Name == g })
	})
	if len(c.Plan.Groups) == 0 {
		c.Plan.Order, c.Plan.Limit = nil, 1
	}
}

// nounAsked is the question's counted noun, the table that holds its columns (a cube's base table) and the columns
// whose values repeat over the rows; no columns when one row is one of it or no column names it.
func (c *Checked) nounAsked(low string) (string, *Table, []Column) {
	asked := c.askedNoun(low)
	if first := firstCounted(low); first != "" && first != asked && c.namesColumn(first) {
		asked = first
	}
	if asked == "" || isTimeUnit(asked) {
		return "", nil, nil
	}
	table := c.Table
	if table.Cube {
		table = c.base
	}
	if table == nil || c.tableWord(singular(asked)) {
		return "", nil, nil
	}
	cols := table.nounColumns(singular(asked))
	if slices.ContainsFunc(cols, table.nearUnique) {
		return "", nil, nil
	}
	return asked, table, cols
}

// firstCounted is the first plural word a question counts, also when it is a word of a value, as couriers is of the
// value Flash Courier: whether a column is named for it decides.
func firstCounted(low string) string {
	m := countAsk.FindStringSubmatch(low)
	if m == nil {
		return ""
	}
	for _, w := range valueWord.FindAllString(m[1], -1) {
		if slices.Contains(askedStops, w) {
			return ""
		}
		if singular(w) != w {
			return w
		}
	}
	return ""
}

// namesColumn says whether a counted noun names a column of the plan's table or of a cube's base table.
func (c *Checked) namesColumn(noun string) bool {
	t := c.Table
	if t.Cube {
		t = c.base
	}
	return t != nil && len(t.nounColumns(singular(noun))) > 0
}

// refuseCubeNoun sends a first cube plan to its base table, since a cube keeps no distinct values of a column; a later
// plan stays, and the count-unit check says what it counts.
func (c *Checked) refuseCubeNoun(asked string, base *Table, cols []Column) error {
	if c.unitSeen {
		return nil
	}
	slog.Info("plan check: column noun", "asked", asked, "table", c.Table.Name, "base", base.Name, "columns", columnNames(cols))
	return &Refusal{Unit: true, UnitNoun: asked, Reason: fmt.Sprintf("the plan counts the rows of the cube %s as %s, but %s are the distinct values of %s, "+
		"which the cube does not keep; plan on the base table %s with {\"name\":%q,\"measure\":\"count\",\"column\":\"<that column>\"}",
		c.Table.Name, asked, asked, strings.Join(columnNames(cols), " or "), base.Name, asked)}
}

// countsRowsOf says whether a measure counts rows, or the rows that hold a value for one of the noun's columns, as the
// model wrote it.
func (c *Checked) countsRowsOf(m Measure, cols []Column) bool {
	if c.plainRowCount(m) {
		return true
	}
	kind, _ := measureKind(m.Measure)
	return !c.Table.Cube && kind == "count" && slices.ContainsFunc(cols, func(col Column) bool { return col.Name == m.Column })
}

// pickNounColumn is the one column of several a counted noun names: the one the model named, else the one whose other
// words the question shares, such as dispatching for "bases dispatched". When none stands out, a first plan goes back
// to the model to name it, and a later plan counts the first column and says which others hold the noun.
func (c *Checked) pickNounColumn(low, asked string, cols []Column, measure string) (Column, error) {
	if len(cols) == 1 {
		return cols[0], nil
	}
	for _, g := range c.given {
		if i := slices.IndexFunc(cols, func(col Column) bool { return col.Name == g.Column }); g.Name == measure && i >= 0 {
			return cols[i], nil
		}
	}
	best, top, tied := Column{}, 0, false
	for _, col := range cols {
		switch n := sharedStems(low, col.Name); {
		case n > top:
			best, top, tied = col, n, false
		case n == top:
			tied = true
		}
	}
	if top > 0 && !tied {
		return best, nil
	}
	if !c.unitSeen {
		return Column{}, &Refusal{Unit: true, UnitNoun: asked, Reason: fmt.Sprintf("the question counts %s, which more than one column holds: %s. "+
			"Count the distinct values of the one the question means: {\"name\":%q,\"measure\":\"count\",\"column\":\"<that column>\"}",
			asked, strings.Join(columnNames(cols), ", "), asked)}
	}
	others := columnNames(cols[1:])
	c.Notes = append(c.Notes, fmt.Sprintf("CEAP counted %s by %s; %s also hold %s.", asked, words(cols[0].Name), strings.Join(others, " and "), asked))
	return cols[0], nil
}

// sharedStems counts the words of a column's name that share their first letters with a word of the question.
func sharedStems(low, column string) int {
	n := 0
	for _, w := range strings.Split(strings.ToLower(column), "_") {
		if len(w) < stemLength || keyWord(w) {
			continue
		}
		for _, q := range valueWord.FindAllString(low, -1) {
			if len(q) >= stemLength && q[:stemLength] == w[:stemLength] {
				n++
				break
			}
		}
	}
	return n
}

// keyWord says whether a word of a column's name only says the column is a key or a count, such as id or num.
func keyWord(w string) bool {
	return countNameFiller[w] || slices.Contains([]string{"id", "ids", "no", "nr", "num", "number", "code", "key"}, w)
}

func columnNames(cols []Column) []string {
	out := make([]string, len(cols))
	for i, col := range cols {
		out[i] = col.Name
	}
	return out
}

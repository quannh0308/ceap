package dataset

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

var placeWords = map[string]string{"country": "countries", "city": "cities", "region": "regions", "state": "states", "store": "stores"}

func DescribeDataset(d Dataset, cols []ColumnProfile) []string {
	if len(d.Schema.About) > 0 {
		return slices.Clone(d.Schema.About)
	}
	noun := d.Schema.RowNoun
	if noun == "" {
		noun = "row"
	}
	first := fmt.Sprintf("%s %ss", formatThousands(d.RowCount), noun)
	if span := describeSpan(findColumn(cols, d.Schema.TimeColumn)); span != "" {
		first += " " + span
	}
	first += describePlaces(cols)
	if len(d.Schema.EntityKey) > 0 {
		first += ", each about one " + readable(strings.Join(d.Schema.EntityKey, " and "))
	}
	first += "."
	second := fmt.Sprintf("It has %d columns", d.ColumnCount)
	if d.Schema.TimeColumn != "" {
		second += ", dated by " + readable(d.Schema.TimeColumn)
	}
	if len(d.Schema.PIIColumns) > 0 {
		second += ", and " + readable(strings.Join(d.Schema.PIIColumns, " and ")) + " is personal data that CEAP never shows"
	}
	return []string{first, second + "."}
}

func DescribeUses(d Dataset, fillable []string) []string {
	if len(d.Schema.GoodFor) > 0 {
		return slices.Clone(d.Schema.GoodFor)
	}
	var out []string
	for _, col := range fillable {
		out = append(out, "Filling in missing "+readable(col)+"s")
	}
	if len(d.Schema.PIIColumns) > 0 {
		out = append(out, "Asking the people in it about their records, where a person is known")
	}
	if d.Schema.TimeColumn != "" {
		out = append(out, "Seeing how the numbers change from day to day")
	}
	return out
}

func findColumn(cols []ColumnProfile, name string) *ColumnProfile {
	for i := range cols {
		if cols[i].Name == name && name != "" {
			return &cols[i]
		}
	}
	return nil
}

func describeSpan(c *ColumnProfile) string {
	if c == nil || c.Min == nil || c.Max == nil {
		return ""
	}
	from, okFrom := parseMonth(*c.Min)
	to, okTo := parseMonth(*c.Max)
	if !okFrom || !okTo {
		return ""
	}
	if from == to {
		return "in " + from
	}
	return "from " + from + " to " + to
}

func parseMonth(v string) (string, bool) {
	if len(v) < 10 {
		return "", false
	}
	t, err := time.Parse("2006-01-02", v[:10])
	if err != nil {
		return "", false
	}
	return t.Format("Jan 2006"), true
}

func describePlaces(cols []ColumnProfile) string {
	for i := range cols {
		if word, ok := placeWords[strings.ToLower(cols[i].Name)]; ok && cols[i].DistinctCount > 1 {
			return fmt.Sprintf(" in %d %s", cols[i].DistinctCount, word)
		}
	}
	return ""
}

func readable(name string) string {
	return strings.ReplaceAll(strings.TrimSpace(name), "_", " ")
}

func formatThousands(n int64) string {
	s := fmt.Sprintf("%d", n)
	var b strings.Builder
	for i, r := range s {
		if i > 0 && n >= 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

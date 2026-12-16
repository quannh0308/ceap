package story

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

var placeWords = map[string]string{"country": "countries", "city": "cities", "region": "regions", "state": "states", "store": "stores"}

func DescribeDataset(d dataset.Dataset, cols []dataset.ColumnProfile) []string {
	if about := slices.DeleteFunc(slices.Clone(d.Schema.About), guesses); len(about) > 0 {
		return about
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

func DescribeUses(d dataset.Dataset, uses []check.Use) []string {
	if len(uses) > 0 {
		return check.MatchUses(d.Schema.GoodFor, uses)
	}
	if d.Schema.TimeColumn != "" {
		return []string{"See how the numbers change from day to day. No ready template fits this data yet, so set your own goal."}
	}
	return []string{"No ready template fits this data yet, so set your own goal."}
}

func ListColumnNames(cols []dataset.ColumnProfile, s dataset.Schema) []string {
	if len(cols) == 0 {
		return slices.Sorted(maps.Keys(s.Meanings))
	}
	out := make([]string, len(cols))
	for i := range cols {
		out[i] = cols[i].Name
	}
	return out
}

func findColumn(cols []dataset.ColumnProfile, name string) *dataset.ColumnProfile {
	for i := range cols {
		if cols[i].Name == name && name != "" {
			return &cols[i]
		}
	}
	return nil
}

func describeSpan(c *dataset.ColumnProfile) string {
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

func describePlaces(cols []dataset.ColumnProfile) string {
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

var guessWords = regexp.MustCompile(`(?i)\b(unspecified|unknown|various|multiple|likely|probably|appears to|seems to|may be|might|suggests?|not explicitly|not mentioned|unclear)\b`)

// guesses says a sentence of the model's story claims what the profile does not prove, so CEAP writes its own sentence instead.
func guesses(sentence string) bool { return guessWords.MatchString(sentence) }

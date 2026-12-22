package writeup

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// QueryRunner runs one read-only query on the data lake and returns its rows.
type QueryRunner interface {
	RunQuery(ctx context.Context, sql string) ([][]string, error)
}

// SelfCheckVersion is the version of the self-check's rules; a brief written under an older one reads as stale, so the
// hourly sweep writes it again under the new rules.
const SelfCheckVersion = 5

// selfCheckPrefix starts the reason of every line the self-check drops.
const selfCheckPrefix = "self-check: "

// volumeLead is a line that counts the data itself: how many readings, rows, records, data points or observations,
// or how many kinds of them, which says how the data was kept, not what it shows.
var volumeLead = regexp.MustCompile(`(?i)^(?:the )?(?:readings|rows|records|data points|observations|measurements)\b`)

// volumeStories are the story statements that count the data itself, for every family of their shape.
var volumeStories = map[string]bool{"kinds": true}

var lineNumber = regexp.MustCompile(`-?\d[\d,]*(?:\.\d+)?`)

// selfCheck is why a learnt line must not reach the brief, or empty when it passes: a line about data volume, a line
// that is not in the owner's words, a line whose brackets do not close, a line that does not say its source's value,
// and a story line whose source query no longer reads rows on the data lake.
func (c *composition) selfCheck(f *Fact) string {
	switch {
	case dataVolume(f):
		return selfCheckPrefix + "it counts how much data there is, not what the data says"
	case UnplainWords(f.Text, false) != "":
		return selfCheckPrefix + "it " + UnplainWords(f.Text, false)
	case strings.Count(f.Text, "(") != strings.Count(f.Text, ")"):
		return selfCheckPrefix + "its brackets do not close"
	}
	s, ok := c.statement(f)
	if !ok {
		return ""
	}
	if s.Value != 0 && !saysValue(f.Text, s.Value) {
		return selfCheckPrefix + fmt.Sprintf("it does not say its source value %v", s.Value)
	}
	if c.lines == nil || s.SQL == "" {
		return ""
	}
	for _, q := range strings.Split(s.SQL, ";\n") {
		rows, err := c.lines.RunQuery(c.ctx, strings.TrimSuffix(strings.TrimSpace(q), ";"))
		switch {
		case err != nil:
			c.rec.Unchecked = append(c.rec.Unchecked, Dropped{Key: f.Key, Reason: "its source query did not run: " + err.Error()})
			return ""
		case len(rows) == 0:
			return selfCheckPrefix + "its source query reads no rows on the data lake"
		}
	}
	c.rec.Checked = append(c.rec.Checked, f.Key)
	return ""
}

func dataVolume(f *Fact) bool {
	if id, ok := strings.CutPrefix(f.Key, "story:"); ok && volumeStories[id] {
		return true
	}
	return volumeLead.MatchString(strings.TrimSpace(f.Text))
}

func (c *composition) statement(f *Fact) (Statement, bool) {
	id, ok := strings.CutPrefix(f.Key, "story:")
	if !ok {
		return Statement{}, false
	}
	for _, s := range c.in.Story {
		if s.ID == id {
			return s, true
		}
	}
	return Statement{}, false
}

// saysValue is whether a line holds its source value, as written or as a share in percent, to the precision the line
// rounds it to.
func saysValue(text string, value float64) bool {
	for _, m := range lineNumber.FindAllString(text, -1) {
		shown, err := strconv.ParseFloat(strings.ReplaceAll(m, ",", ""), 64)
		n := math.Abs(shown)
		if err != nil {
			continue
		}
		value := math.Abs(value)
		for _, v := range []float64{value, 100 * value, value / 100, 1 + value/100} {
			if near(n, v) {
				return true
			}
		}
	}
	return false
}

func near(shown, value float64) bool {
	if value == 0 {
		return shown == 0
	}
	return math.Abs(shown-value) <= math.Max(0.051, 0.006*math.Abs(value))
}

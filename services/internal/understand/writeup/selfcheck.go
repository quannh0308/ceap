package writeup

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// QueryRunner runs one read-only query on the data lake and returns its rows.
type QueryRunner interface {
	RunQuery(ctx context.Context, sql string) ([][]string, error)
}

// SelfCheckVersion is the version of the self-check's rules; a brief written under an older one reads as stale, so the
// hourly sweep writes it again under the new rules.
const SelfCheckVersion = 10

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
	case strings.HasPrefix(f.Key, skipKey):
		return selfCheckPrefix + "it says what CEAP did not do, not what the data says"
	case dataVolume(f):
		return selfCheckPrefix + "it counts how much data there is, not what the data says"
	case UnplainWords(f.Text, false) != "":
		return selfCheckPrefix + "it " + UnplainWords(f.Text, false)
	case strings.Count(f.Text, "(") != strings.Count(f.Text, ")"):
		return selfCheckPrefix + "its brackets do not close"
	case CountMismatch(f.Text) != "":
		return selfCheckPrefix + CountMismatch(f.Text)
	case OnlyDates(f.Text):
		return selfCheckPrefix + "its only numbers are dates, so it says no value"
	case c.tooFewCycles(f.Text) != "":
		return selfCheckPrefix + c.tooFewCycles(f.Text)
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

// skipKey starts the key of a finder's skip reason: what CEAP did not run, which is never something learnt.
const skipKey = "skip:"

var spelled = map[string]int{"two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10}

// countedList is a line that announces how many items it lists, as in "Three kinds of zones: a, b and c."
var countedList = regexp.MustCompile(`(?i)^(?:the |there are |of )?(two|three|four|five|six|seven|eight|nine|ten|\d+) [a-z]+(?: of [a-z -]+)?: (.+?)\.?$`)

var listAnd = regexp.MustCompile(`,? and `)

// CountMismatch says why a line's count does not equal the items it lists, or is empty when it does or announces no
// count. Items part with semicolons when any item holds a comma, else with commas and a last "and".
func CountMismatch(text string) string {
	m := countedList.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return ""
	}
	said, ok := spelled[strings.ToLower(m[1])]
	if !ok {
		said, _ = strconv.Atoi(m[1])
	}
	list := m[2]
	var items []string
	if strings.Contains(list, ";") {
		items = strings.Split(strings.Replace(list, "; and ", "; ", 1), ";")
	} else {
		items = strings.Split(listAnd.ReplaceAllString(list, ", "), ",")
	}
	if said == len(items) {
		return ""
	}
	return fmt.Sprintf("it says %d but lists %d", said, len(items))
}

var (
	dateForms = regexp.MustCompile(`(?i)\b(?:\d{4}-\d{2}(?:-\d{2})?|\d{1,2} (?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]* \d{4}|(?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]* \d{1,2}(?:, \d{4})?|\d{1,2} (?:jan|feb|mar|apr|may|jun|jul|aug|sep|oct|nov|dec)[a-z]*|(?:19|20)\d\d|\d{1,2}:\d{2})\b`)
	anyDigit  = regexp.MustCompile(`\d`)
)

// OnlyDates says a line holds numbers, but every one of them is a date, a year or a time of day: it says when, never
// how much, so it is no learnt value.
func OnlyDates(text string) bool {
	return anyDigit.MatchString(text) && !anyDigit.MatchString(dateForms.ReplaceAllString(text, ""))
}

// Cycle patterns need the cycle to repeat: an hour-of-day pattern needs 14 days of data, a weekday one 8 weeks.
const (
	hourCycleDays    = 14
	weekdayCycleDays = 56
)

var (
	hourPattern    = regexp.MustCompile(`(?i)\bhours? of the day\b|\bout of 24 hours\b|\bat \d{1,2}:00\b|\b\d{1,2}:00 (?:and|to) \d{1,2}:00\b`)
	weekdayPattern = regexp.MustCompile(`(?i)\b(?:day of the week|weekdays?|weekends?|mondays?|tuesdays?|wednesdays?|thursdays?|fridays?|saturdays?|sundays?)\b`)
)

// tooFewCycles is why a line that tells an hour-of-day or a weekday pattern must not reach the brief: the data spans
// too few of that cycle for it to be a pattern, not a one-off.
func (c *composition) tooFewCycles(text string) string {
	days := spanDays(c.main, c.in.Tables)
	switch {
	case days <= 0:
		return ""
	case days < hourCycleDays && hourPattern.MatchString(text):
		return fmt.Sprintf("it tells an hour-of-day pattern, but the data spans %d days, under the %d it takes", days, hourCycleDays)
	case days < weekdayCycleDays && weekdayPattern.MatchString(text):
		return fmt.Sprintf("it tells a weekday pattern, but the data spans %d days, under the %d it takes", days, weekdayCycleDays)
	}
	return ""
}

// spanDays is the days the main table's range covers, from the same tables the opening sentence dates.
func spanDays(main Table, tables []Table) int {
	from, to := main.From, main.To
	if from == "" || to == "" {
		for _, t := range tables {
			if t.From != "" && (from == "" || t.From < from) {
				from = t.From
			}
			to = max(to, t.To)
		}
	}
	a, errA := time.Parse(time.DateOnly, from)
	b, errB := time.Parse(time.DateOnly, to)
	if errA != nil || errB != nil {
		return 0
	}
	return int(b.Sub(a).Hours()/24) + 1
}

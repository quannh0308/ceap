// Package plain is the one wording layer for the lines CEAP's blocks write: the API passes every run sentence,
// block sentence and Pipeline step through Text before a page shows it, and Leaks finds what Text could not word.
package plain

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	lagMap    = regexp.MustCompile(`lags map\[((?:[\w-]+:\[[\d ]*\]\s*)+)\]`)
	lagBand   = regexp.MustCompile(`([\w-]+):\[([\d ]*)\]`)
	tableID   = regexp.MustCompile(`\b(?:ceap\.)?(?:ds|score)_[a-z0-9_]+\b`)
	personID  = regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	moveBy    = regexp.MustCompile(` \((accept|auto_promote|rollback|retire) by [^)]*\)`)
	reasonKey = regexp.MustCompile(`\brule:([a-z0-9_]+)`)
	scoresOf  = regexp.MustCompile(`\bscores of ([a-z_]+) from `)
	byRule    = regexp.MustCompile(` by the ([a-z ]+?) rule\b`)
	barCheck  = regexp.MustCompile(`\b([a-z]+(?:_[a-z]+)+) (\d+(?:\.\d+)?) against a bar of (\d+(?:\.\d+)?)`)
	isoTime   = regexp.MustCompile(`\b(\d{4})-(\d{2})-(\d{2})(?:[T ](\d{2}):(\d{2})(?::\d{2}(?:\.\d+)?)?Z?)?\b`)
	snakeCase = regexp.MustCompile(`\b[a-z]+(?:_[a-z0-9]+)+\b`)
	oneMany   = regexp.MustCompile(`\b1 (trial|run|list|day|unit|model)s\b`)
	usdMills  = regexp.MustCompile(`\b(\d+\.\d{3,})( (?:of \d+(?:\.\d+)? )?USD)`)
	bareCount = regexp.MustCompile(`(^|[^\d.,:-])(\d{4,})([^\d:-]|$)`)
	year      = regexp.MustCompile(`^(19|20)\d\d$`)
)

var months = []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}

// keyWords says the reason and decision keys the blocks write; any other snake_case key reads with its underscores as
// spaces.
var keyWords = map[string]string{
	"trust_hold": "held back by a trust check", "opted_out": "opted out", "cool_down": "in cool-down", "bad_score": "had no usable score",
	"spike_recall": "share of the known spikes it found", "change_recall": "share of the known changes it found",
}

var selectRules = map[string]string{
	"top n": "the highest scores first", "top n per group": "the highest scores in each group", "bottom n": "the lowest first",
	"bottom n per group": "the lowest in each group", "peak": "the busiest and slowest hours", "at least": "every score at or above the bar",
	"at most": "every score at or below the bar", "segment in": "whole groups", "program": "the program's own rules",
}

var moveWords = map[string]string{
	"accept": " (accepted on the recipe page)", "auto_promote": ": the accepted recipe version passed its bar again, so CEAP made it live by itself",
	"rollback": " (rolled back on the recipe page)", "retire": " (retired on the recipe page)",
}

// Text words one block line for an owner: lag maps, table ids, person ids, reason and setting keys, rule names, ISO
// times, money and long counts. Text is idempotent, so a line worded twice reads the same.
func Text(s string) string {
	s = lagMap.ReplaceAllStringFunc(s, lagWords)
	s = moveBy.ReplaceAllStringFunc(s, func(m string) string { return moveWords[moveBy.FindStringSubmatch(m)[1]] })
	s = scoresOf.ReplaceAllString(s, "$1 scores from ")
	s = tableID.ReplaceAllStringFunc(s, tableWords)
	s = personID.ReplaceAllString(s, "a teammate")
	s = reasonKey.ReplaceAllStringFunc(s, func(m string) string {
		return "that fail the rule " + strings.ReplaceAll(reasonKey.FindStringSubmatch(m)[1], "_", " ")
	})
	s = byRule.ReplaceAllStringFunc(s, func(m string) string {
		if w, ok := selectRules[byRule.FindStringSubmatch(m)[1]]; ok {
			return ": " + w
		}
		return m
	})
	s = barCheck.ReplaceAllStringFunc(s, barWords)
	s = snakeCase.ReplaceAllStringFunc(s, func(k string) string {
		if w, ok := keyWords[k]; ok {
			return w
		}
		return strings.ReplaceAll(k, "_", " ")
	})
	s = isoTime.ReplaceAllStringFunc(s, isoWords)
	s = oneMany.ReplaceAllString(s, "1 $1")
	s = usdMills.ReplaceAllStringFunc(s, func(m string) string {
		p := usdMills.FindStringSubmatch(m)
		return cents(p[1]) + mills.ReplaceAllStringFunc(p[2], cents)
	})
	return counts(s)
}

var mills = regexp.MustCompile(`\d+\.\d{3,}`)

func cents(n string) string {
	f, _ := strconv.ParseFloat(n, 64)
	return strconv.FormatFloat(f, 'f', 2, 64)
}

func lagWords(m string) string {
	var bands []string
	for _, b := range lagBand.FindAllStringSubmatch(lagMap.FindStringSubmatch(m)[1], -1) {
		bands = append(bands, fmt.Sprintf("for days %s the same hour %s days earlier", strings.Replace(b[1], "-", " to ", 1), listWords(strings.Fields(b[2]))))
	}
	return "past values (" + strings.Join(bands, "; ") + ")"
}

func tableWords(id string) string {
	switch {
	case strings.Contains(id, "find_forecast"):
		return "the forecast table"
	case strings.Contains(id, "find_"):
		return "the finder's table"
	case strings.Contains(id, "score_"):
		return "the scores its model wrote"
	}
	return "your data table"
}

func barWords(m string) string {
	p := barCheck.FindStringSubmatch(m)
	name := keyWords[p[1]]
	if name == "" {
		name = strings.ReplaceAll(p[1], "_", " ")
	}
	v, _ := strconv.ParseFloat(p[2], 64)
	bar, _ := strconv.ParseFloat(p[3], 64)
	if strings.HasPrefix(name, "share of") {
		return fmt.Sprintf("the %s was %.0f%%, and it needs %.0f%%", name, 100*v, 100*bar)
	}
	return fmt.Sprintf("%s was %s, and it needs %s", name, p[2], p[3])
}

func isoWords(m string) string {
	p := isoTime.FindStringSubmatch(m)
	mo, _ := strconv.Atoi(p[2])
	d, _ := strconv.Atoi(p[3])
	if mo < 1 || mo > 12 {
		return m
	}
	day := fmt.Sprintf("%d %s %s", d, months[mo-1], p[1])
	if p[4] == "" {
		return day
	}
	return day + " " + p[4] + ":" + p[5]
}

func counts(s string) string {
	return bareCount.ReplaceAllStringFunc(s, func(m string) string {
		p := bareCount.FindStringSubmatch(m)
		if len(p[2]) == 4 && year.MatchString(p[2]) {
			return m
		}
		return p[1] + comma(p[2]) + p[3]
	})
}

func comma(n string) string {
	var b strings.Builder
	for i, r := range n {
		if i > 0 && (len(n)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

func listWords(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// leaks are the raw forms a page must never show an owner.
var leaks = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"person id", personID}, {"ISO time", isoTime}, {"table id", tableID}, {"raw key", snakeCase}, {"raw map", regexp.MustCompile(`\bmap\[`)},
	{"reason key", reasonKey},
}

// pageLeaks are the forms CEAP's own page checks also find: a blank where a name should be, CEAP's error kind, a count
// of units with no noun, a judge check left in its raw form and a rule expression.
var pageLeaks = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"blank name", twoSpace}, {"error kind", regexp.MustCompile(`\b(?:permanent|transient): `)},
	{"unit count with no noun", regexp.MustCompile(`\b\d[\d,]* (?:scored )?units\b`)},
	{"raw judge check", regexp.MustCompile(`\b[a-z]+(?: [a-z]+)? -?\d+(?:\.\d+)? against a bar of\b`)},
	{"rule expression", regexp.MustCompile(`[a-z_]\s?(?:>=|<=|!=|<>|=)\s?'?[\w.]`)}, {"rule expression", regexp.MustCompile(`(?i)\bis not null\b`)},
}

// PageLeaks lists every raw form Leaks finds, and the forms only CEAP's page checks look for.
func PageLeaks(line string) []Leak {
	out := Leaks(line)
	for _, l := range pageLeaks {
		for _, m := range l.re.FindAllString(line, -1) {
			out = append(out, Leak{Kind: l.kind, Text: m})
		}
	}
	return out
}

// Leak is one raw form found in a line a page shows.
type Leak struct {
	Kind, Text string
}

var (
	errorKind = regexp.MustCompile(`^(?:permanent|transient|retryable|fatal|error)\s*:\s*`)
	twoSpace  = regexp.MustCompile(`([a-z]) {2,}([a-z])`)
)

// Failure words the reason a run or block failed with the same layer, and drops CEAP's own error kind (permanent:) from
// its front. A blank where a name should be ("the  rule") stays, so Leaks can find it.
func Failure(s string) string {
	s = errorKind.ReplaceAllString(strings.TrimSpace(s), "")
	if s == "" {
		return s
	}
	return Text(strings.ToUpper(s[:1]) + s[1:])
}

// Leaks lists the raw forms left in a line after Text worded it: a person id, an ISO time, a table id, a snake_case key,
// a Go map or a reason key.
func Leaks(line string) []Leak {
	var out []Leak
	for _, l := range leaks {
		for _, m := range l.re.FindAllString(line, -1) {
			out = append(out, Leak{Kind: l.kind, Text: m})
		}
	}
	return out
}

package analyst

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// causeWords are the spec 47 cause words (askceap/ask.go causeWords); a claim that holds one is never shown.
var causeWords = regexp.MustCompile(`(?i)\b(cause[sd]?|because|raises?|effects?|affects?|why|reasons?|lead to|leads to|drives?|makes?)\b`)

func pct(v float64) string { return strconv.FormatFloat(math.Round(v*1000)/10, 'f', 1, 64) + "%" }

func pctNumber(v float64) float64 { return math.Abs(math.Round(v*1000) / 10) }

func round(v float64) float64 {
	if math.Abs(v) >= 100 {
		return math.Round(v)
	}
	return math.Round(v*1000) / 1000
}

func number(v float64) string { return strconv.FormatFloat(round(v), 'f', -1, 64) }

// addNumbers puts every number a finding sentence may say into the answer's numbers: the values, the changes and
// the numeric keys and filter values of the check.
func addNumbers(n map[string]float64, o *Outcome, c *Check) {
	i := len(n)
	put := func(v float64) {
		n[strconv.Itoa(i)] = v
		i++
	}
	put(round(o.First))
	put(round(o.Last))
	if isShare(o) {
		put(pctNumber(o.First))
		put(pctNumber(o.Last))
	}
	put(pctNumber((o.Last - o.First) / math.Abs(o.First)))
	if o.Against != nil {
		put(pctNumber(*o.Against))
		put(pctNumber(o.Change()))
	}
	keys := []string{o.FirstAt, o.LastAt}
	if c.Plan != nil {
		for _, f := range c.Plan.Filters {
			keys = append(keys, fmt.Sprint(f.Value))
		}
	}
	for _, s := range keys {
		for _, tok := range digits.FindAllString(s, -1) {
			if v, err := strconv.ParseFloat(tok, 64); err == nil {
				put(v)
			}
		}
	}
}

var digits = regexp.MustCompile(`\d+(\.\d+)?`)

// sentence writes the finding from the check's numbers. The analyst's claim leads it only when it holds no cause
// word and CheckPhrase passes on it with these numbers.
func sentence(r *Result, outs []Outcome) string {
	parts := make([]string, 0, len(outs))
	for i := range outs {
		o := &outs[i]
		s := fmt.Sprintf("%s went from %s for %s to %s for %s (%s)", subject(o), shown(o, o.First), keyWords(o.Key, o.FirstAt), shown(o, o.Last), keyWords(o.Key, o.LastAt), signed(o.Last, o.First))
		if o.Against != nil {
			s += fmt.Sprintf(", against %s for %s", pct(*o.Against), cmp.Or(o.AgainstWords, "all places"))
		}
		parts = append(parts, s)
	}
	text := strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(parts) > 1 {
		text += "; " + strings.Join(parts[1:], "; ")
	}
	text = SayFilters(text) + "."
	r.Claim = cutWords.ReplaceAllString(r.Claim, "from "+keyWords(outs[0].Key, outs[0].FirstAt))
	a := cube.Answer{Numbers: r.Numbers, Strength: cube.StrengthObserved, Text: text}
	if !causeWords.MatchString(r.Claim) && !claimsRate(r.Claim, outs) && cube.CheckPhrase(r.Claim, r.Claim+" "+text, a) == nil {
		return strings.TrimRight(r.Claim, ". ") + ". " + text
	}
	return text
}

var cutWords = regexp.MustCompile(`(?i)\b(after|since|from) the cut( date| day)?\b`)

var rateWords = regexp.MustCompile(`(?i)\b(share|rate|percent|proportion|fraction)\b`)

// claimsRate says whether the claim speaks of a share or rate that its check did not read, such as a share claim
// checked on a row count; such a claim never leads the sentence.
func claimsRate(claim string, outs []Outcome) bool {
	if !rateWords.MatchString(claim) {
		return false
	}
	for i := range outs {
		if isShare(&outs[i]) || strings.HasPrefix(outs[i].Measure, "mean:") {
			return false
		}
	}
	return true
}

// subject names what an outcome counts, with the plan's filters, so two plans on one measure read apart.
func subject(o *Outcome) string {
	w := measureWords(readableName(o.Words, o.Measure))
	var kept []string
	for _, f := range strings.Split(o.Filter, "; ") {
		if col, _, _ := strings.Cut(strings.TrimSpace(f), " "); col != "" && !slices.Contains([]string{"day", "month", "year"}, col) {
			kept = append(kept, strings.ReplaceAll(strings.TrimSpace(f), "_", " "))
		}
	}
	if len(kept) > 0 {
		w += " where " + strings.Join(kept, " and ")
	}
	return w
}

// wordName is a measure name that reads as words: letters only, with one word of three letters or more.
var wordName = regexp.MustCompile(`^[A-Za-z][A-Za-z _-]*$`)
var longWord = regexp.MustCompile(`[A-Za-z]{3,}`)

// readableName is the name a sentence gives a measure, for any plan: its own name when that reads as words, else its
// definition in words, so a code such as "M1" or a definition such as "share:outcome/rows" never reaches a page.
func readableName(name, measure string) string {
	if wordName.MatchString(name) && longWord.MatchString(name) {
		return name
	}
	kind, rest, _ := strings.Cut(measure, ":")
	num, den, _ := strings.Cut(rest, "/")
	switch {
	case measure == "rows" || measure == "count" || measure == "":
		return "rows"
	case kind == "share" && num == "outcome":
		return "share of " + cmp.Or(strings.ReplaceAll(den, "_", " "), "rows") + " with the outcome"
	case kind == "share":
		return "share of " + cmp.Or(strings.ReplaceAll(den, "_", " "), "rows") + " that are " + strings.ReplaceAll(num, "_", " ")
	case kind == "mean":
		return "mean " + strings.ReplaceAll(rest, "_", " ")
	case kind == "sum":
		return "total " + strings.ReplaceAll(rest, "_", " ")
	}
	return strings.NewReplacer(":", " ", "/", " per ", "_", " ").Replace(measure)
}

var shortWords = strings.NewReplacer("fpm", "fare per mile", "avg", "mean", "cnt", "count", "pct", "share")

// measureWords reads a plan's measure name as words: "Ride_count" reads "ride count", "fpm" reads "fare per mile".
func measureWords(name string) string {
	words := strings.Fields(strings.ToLower(strings.ReplaceAll(name, "_", " ")))
	for i, w := range words {
		words[i] = shortWords.Replace(w)
	}
	return strings.Join(words, " ")
}

// isShare is whether an outcome is a share between 0 and 1, which reads as a percent.
func isShare(o *Outcome) bool {
	return (strings.HasPrefix(o.Measure, "share:") || strings.Contains(strings.ToLower(o.Words), "share")) &&
		o.First >= 0 && o.First <= 1 && o.Last >= 0 && o.Last <= 1
}

// shown writes one value of an outcome: a share as a percent, a count with thousands separators.
func shown(o *Outcome, v float64) string {
	if isShare(o) {
		return pct(v)
	}
	r := round(v)
	if math.Abs(r) < 1000 || r != math.Trunc(r) {
		return number(v)
	}
	digits := strconv.FormatInt(int64(math.Abs(r)), 10)
	var b strings.Builder
	if r < 0 {
		b.WriteByte('-')
	}
	for i, c := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	return b.String()
}

func signed(last, first float64) string {
	c := (last - first) / math.Abs(first)
	if c > 0 {
		return "+" + pct(c)
	}
	return pct(c)
}

// Counts are the ideas by verdict and the novel held ideas, the only ones that show.
type Counts struct {
	Tested    int
	Held      int
	DidNot    int
	Cannot    int
	Repeat    int
	NovelHeld int
}

// Count sums the verdicts.
func Count(rs []Result) Counts {
	c := Counts{}
	for i := range rs {
		switch rs[i].Verdict {
		case VerdictHeld:
			c.Held++
		case VerdictDidNotHold:
			c.DidNot++
		case VerdictCannotCheck:
			c.Cannot++
			continue
		case VerdictRepeat:
			c.Repeat++
		}
		c.Tested++
		if rs[i].Novel {
			c.NovelHeld++
		}
	}
	return c
}

// Line is the count line, for example "CEAP tested 12 ideas: 7 held, 4 did not, 1 could not be checked." A repeat
// is said as an idea the page already shows and does not count as held.
func (c Counts) Line() string {
	line := fmt.Sprintf("CEAP tested %d %s: %d held, %d did not", c.Tested, plural(c.Tested, "idea"), c.NovelHeld, c.DidNot)
	if c.Repeat > 0 {
		line += fmt.Sprintf(", %d repeated a number already shown", c.Repeat)
	}
	if c.Cannot > 0 {
		line += fmt.Sprintf(". %d more could not be checked, so %s not counted", c.Cannot, map[bool]string{true: "it is", false: "they are"}[c.Cannot == 1])
	}
	return line + "."
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

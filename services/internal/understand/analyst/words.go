package analyst

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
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
		s := fmt.Sprintf("%s went from %s for %s to %s for %s (%s)", o.Words, number(o.First), o.FirstAt, number(o.Last), o.LastAt, signed(o.Last, o.First))
		if o.Against != nil {
			s += fmt.Sprintf(", against %s for %s", pct(*o.Against), cmp.Or(o.AgainstWords, "all places"))
		}
		parts = append(parts, s)
	}
	text := strings.ToUpper(parts[0][:1]) + parts[0][1:]
	if len(parts) > 1 {
		text += "; " + strings.Join(parts[1:], "; ")
	}
	text += "."
	a := cube.Answer{Numbers: r.Numbers, Strength: cube.StrengthObserved, Text: text}
	if !causeWords.MatchString(r.Claim) && cube.CheckPhrase(r.Claim, r.Claim+" "+text, a) == nil {
		return r.Claim + " " + text
	}
	return text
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
	c := Counts{Tested: len(rs)}
	for i := range rs {
		switch rs[i].Verdict {
		case VerdictHeld:
			c.Held++
		case VerdictDidNotHold:
			c.DidNot++
		case VerdictCannotCheck:
			c.Cannot++
		case VerdictRepeat:
			c.Repeat++
		}
		if rs[i].Novel {
			c.NovelHeld++
		}
	}
	return c
}

// Line is the count line, for example "CEAP tested 12 ideas: 7 held, 4 did not, 1 could not be checked." A repeat
// is said as an idea the page already shows and does not count as held.
func (c Counts) Line() string {
	line := fmt.Sprintf("CEAP tested %d %s: %d held, %d did not, %d could not be checked", c.Tested, plural(c.Tested, "idea"), c.NovelHeld, c.DidNot, c.Cannot)
	if c.Repeat > 0 {
		line += fmt.Sprintf(", %d repeated what the page shows", c.Repeat)
	}
	return line + "."
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

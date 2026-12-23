package askceap

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// rankValue is the value a ranked plan orders a result row by.
func (c *Checked) rankValue(r []string) (float64, bool) {
	if !c.ranked() {
		return 0, false
	}
	g, ok := c.readRow(r, len(c.Plan.Groups))
	if !ok {
		return 0, false
	}
	v, ok := g.Values[c.Plan.Order[0].Column]
	return v, ok
}

// withTies is the count of rows to show grown past n while the next row ranks the same as the last one shown, so
// a top or bottom N never cuts between two groups of the same value: Queens and Manhattan both have 69 zones.
func (c *Checked) withTies(rows [][]string, n int) int {
	if n <= 0 || n >= len(rows) {
		return n
	}
	last, ok := c.rankValue(rows[n-1])
	if !ok {
		return n
	}
	for n < len(rows) {
		if v, ok := c.rankValue(rows[n]); !ok || v != last {
			break
		}
		n++
	}
	return n
}

// tied are the shown groups that rank the same as the last one shown, when more than one does.
func (c *Checked) tied(r *Result) []Group {
	if !c.ranked() || len(r.Groups) < 2 {
		return nil
	}
	name := c.Plan.Order[0].Column
	last := r.Groups[len(r.Groups)-1].Values[name]
	var out []Group
	for _, g := range r.Groups {
		if v, ok := g.Values[name]; ok && v == last {
			out = append(out, g)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

// tieText says which shown groups tie and on what, or that every group ties when no other group exists: a ranked
// answer that names one winner of a tie hides the others.
func (c *Checked) tieText(r *Result, phrases Phrases) string {
	tied := c.tied(r)
	if len(tied) == 0 {
		return ""
	}
	name := c.Plan.Order[0].Column
	var keys []string
	for _, g := range tied {
		keys = append(keys, keyText(g.Keys))
	}
	phrase := phrases[numberName(name, tied[0].Keys)]
	if len(tied) == len(r.Groups) && !r.More && r.Hidden == 0 {
		return fmt.Sprintf("Every %s ties: %s each have %s.", c.tiedNoun(), andList(keys), phrase)
	}
	if len(r.Groups) <= c.Plan.Limit && !slices.ContainsFunc(tied, func(g Group) bool { return slices.Equal(g.Keys, r.Groups[0].Keys) }) {
		return ""
	}
	return fmt.Sprintf("%s tie, each with %s.", capitalize(andList(keys)), phrase)
}

var whichNoun = regexp.MustCompile(`(?i)\b(?:which|what)\s+([\pL]{3,})\b`)

// auxWords follow "which" or "what" without naming a group: "what is", "which were".
var auxWords = []string{"are", "was", "were", "has", "have", "had", "does", "did", "the", "kind", "type", "share", "percentage", "fraction"}

// askedGroup is the noun a question names its groups by, as "house" in "which house has the fewest readings": a tie
// line names the groups the way the question does, not by the column that holds them.
func askedGroup(text string) string {
	m := whichNoun.FindStringSubmatch(text)
	if len(m) < 2 || slices.Contains(auxWords, strings.ToLower(m[1])) {
		return ""
	}
	return singular(strings.ToLower(m[1]))
}

// tiedNoun names the tied groups: by the question's own noun for them when the plan has one group, else by the
// columns' words.
func (c *Checked) tiedNoun() string {
	if c.groupNoun != "" && len(c.Plan.Groups) == 1 {
		return c.groupNoun
	}
	return c.groupWords()
}

func (c *Checked) groupWords() string {
	var out []string
	for _, g := range c.Plan.Groups {
		out = append(out, c.columnWords(g))
	}
	return strings.Join(out, " and ")
}

func andList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// dropRepeatedBlank takes out a "no value for <column>" the model wrote again after a phrase that already says it:
// "362,793 warn lines with no value for host had no value for host" keeps the phrase's own clause only.
func (c *Checked) dropRepeatedBlank(out string) string {
	if !c.blank || len(c.Plan.Groups) != 1 {
		return out
	}
	clause := BlankWords + " for " + c.columnWords(c.Plan.Groups[0])
	first := strings.Index(out, clause)
	if first < 0 {
		return out
	}
	head, tail := out[:first+len(clause)], out[first+len(clause):]
	for {
		i := strings.Index(tail, clause)
		if i < 0 {
			return head + tail
		}
		start := strings.TrimRight(tail[:i], " ")
		if j := strings.LastIndex(start, " "); j >= 0 && slices.Contains([]string{"had", "has", "have", "with", "of"}, start[j+1:]) {
			start = start[:j]
		} else if slices.Contains([]string{"had", "has", "have", "with", "of"}, start) {
			start = ""
		}
		tail = start + tail[i+len(clause):]
	}
}

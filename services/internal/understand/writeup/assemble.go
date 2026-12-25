package writeup

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

const (
	CheckReply   = "reply"
	noteNone     = "CEAP suggests nothing yet: no action passed its checks."
	noteMore     = "CEAP suggests nothing more: no other action passed its checks."
	noteUnfit    = "%d more %s did not fit here: see Actions."
	learntNone   = "No finding to show here yet: CEAP's checks held back every sentence it wrote about this data. Counts shown elsewhere on this page are read straight from the data."
	sectionList  = "analysed,learnt,suggests"
	minFoldWords = 3
)

func sections() []string { return strings.Split(sectionList, ",") }

// request is the one Bedrock request of a rebuild: each section's items with their placeholders and word limits.
func (c *composition) request() request {
	req := request{Family: c.in.Name, RowNoun: plural(c.main.Noun, 2), Role: strings.ReplaceAll(c.in.Role, "_", " "), Rules: wordsRules}
	for _, sec := range sections() {
		rs := reqSection{ID: sec, MaxWords: c.modelWords(sec)}
		for _, id := range c.order[sec] {
			rs.Items = append(rs.Items, requestItem(c.facts[id]))
		}
		req.Sections = append(req.Sections, rs)
	}
	return req
}

// modelWords is a section's budget less the words code adds around Bedrock's: headings, numbers, chips and controls.
func (c *composition) modelWords(sec string) int {
	ids := c.order[sec]
	switch sec {
	case SectionLearnt:
		return Budgets[sec] - learntWords(c.items(make([]string, len(ids))))
	case SectionSuggests:
		return Budgets[sec] - suggestsWords(c.suggestions(make([]string, len(ids))), c.note())
	}
	return Budgets[sec] - analysedWords("", c.in.Domain.State)
}

// apply checks Bedrock's reply section by section and keeps each section that passes; it answers the checks each
// failed section failed.
func (c *composition) apply(got reply, err error) map[string][]string {
	failed := map[string][]string{}
	for _, sec := range sections() {
		if c.done[sec] {
			continue
		}
		if err != nil {
			failed[sec] = []string{CheckReply}
			c.rec.Checks[sec] = append(c.rec.Checks[sec], Rendered{Text: err.Error(), Failed: failed[sec]})
			continue
		}
		texts, fails := c.check(sec, got[sec])
		if len(fails) > 0 {
			failed[sec] = fails
			continue
		}
		c.set(sec, texts)
		c.markDone(sec)
	}
	return failed
}

func (c *composition) markDone(sec string) {
	c.done[sec] = true
}

// check renders every item of a section, then checks that each picked fact is cited once and the section fits.
func (c *composition) check(sec string, items []replyItem) (texts, fails []string) {
	want := c.order[sec]
	texts = make([]string, len(want))
	cited := map[string]int{}
	for _, it := range items {
		r := render(it.Text, c.facts, c.in.FeePolicy)
		c.rec.Checks[sec] = append(c.rec.Checks[sec], r)
		fails = append(fails, r.Failed...)
		for _, id := range r.Facts {
			cited[id]++
			if i := slices.Index(want, id); i >= 0 && len(r.Facts) == 1 {
				texts[i] = r.Text
			}
		}
	}
	var whole []string
	for id, n := range cited {
		if n != 1 || !slices.Contains(want, id) {
			whole = append(whole, CheckPlaceholder)
		}
	}
	if len(cited) < len(want) {
		whole = append(whole, CheckPlaceholder)
	}
	if len(fails)+len(whole) == 0 && c.words(sec, texts) > Budgets[sec] {
		whole = append(whole, CheckBudget)
	}
	if len(whole) > 0 {
		c.rec.Checks[sec] = append(c.rec.Checks[sec], Rendered{Failed: unique(whole)})
	}
	return texts, unique(append(fails, whole...))
}

func (c *composition) words(sec string, texts []string) int {
	return c.sectionWords(sec, c.factsIn(sec, len(texts)), texts)
}

// sectionWords counts a section's visible words with the given facts and texts: headings, item numbers, chips,
// source links and controls included.
func (c *composition) sectionWords(sec string, fs []Fact, texts []string) int {
	switch sec {
	case SectionLearnt:
		return learntWords(itemsOf(fs, texts))
	case SectionSuggests:
		return suggestsWords(suggestionsOf(fs, texts), noteFor(len(fs), c.unfit))
	}
	return analysedWords(strings.Join(texts, " "), c.in.Domain.State)
}

// useTemplates writes each section Bedrock's words did not pass with its code template, which fit picks to its budget.
func (c *composition) useTemplates() {
	for _, sec := range sections() {
		if c.done[sec] {
			continue
		}
		c.rec.Template = append(c.rec.Template, sec)
		c.set(sec, c.codeTexts(c.order[sec]))
	}
}

func (c *composition) codeTexts(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = c.facts[id].Text
	}
	return out
}

func (c *composition) set(sec string, texts []string) {
	switch sec {
	case SectionLearnt:
		c.rec.Learnt = c.items(texts)
	case SectionSuggests:
		c.rec.Suggests, c.rec.Note = c.suggestions(texts), c.note()
	default:
		c.rec.Analysed = c.analysed(strings.Join(texts, " "))
	}
}

func (c *composition) note() string { return noteFor(len(c.order[SectionSuggests]), c.unfit) }

// noteFor says why Suggests holds fewer than 3 actions: none passed its checks, or the rest did not fit.
func noteFor(n, unfit int) string {
	switch {
	case n < maxItems && unfit > 0:
		return fmt.Sprintf(noteUnfit, unfit, plural("action", int64(unfit)))
	case n == 0:
		return noteNone
	case n < maxItems:
		return noteMore
	}
	return ""
}

func (c *composition) factsIn(sec string, n int) []Fact {
	out := make([]Fact, 0, n)
	for _, id := range c.order[sec][:n] {
		out = append(out, *c.facts[id])
	}
	return out
}

func (c *composition) items(texts []string) []Item {
	return itemsOf(c.factsIn(SectionLearnt, len(texts)), texts)
}

func (c *composition) suggestions(texts []string) []Suggestion {
	return suggestionsOf(c.factsIn(SectionSuggests, len(texts)), texts)
}

func itemsOf(fs []Fact, texts []string) []Item {
	out := []Item{}
	for i := range fs {
		f := &fs[i]
		out = append(out, Item{Text: texts[i], Strength: f.Strength, ReadAs: checkedFold(newToItem(f.ReadAs, texts[i]), f), Link: f.Link,
			Source: sourceRef(f.Source), Practice: f.Practice})
	}
	if len(out) == 0 {
		out = append(out, Item{Text: learntNone, Strength: StrengthObserved})
	}
	return out
}

// suggestionsOf shows each source link once: an action whose source an earlier action already links shows none.
func suggestionsOf(fs []Fact, texts []string) []Suggestion {
	out := []Suggestion{}
	linked := map[string]bool{}
	for i := range fs {
		f := &fs[i]
		src := sourceRef(f.Source)
		if src != nil && linked[src.URL] {
			src = nil
		} else if src != nil {
			linked[src.URL] = true
		}
		out = append(out, Suggestion{Text: texts[i], ActionID: f.Action.ID, Kind: f.Action.Kind, Who: f.Action.Who,
			Mode: f.Action.Mode, State: f.Practice, Source: src})
	}
	return out
}

func (c *composition) analysed(text string) Analysed {
	d := c.in.Domain
	a := Analysed{Text: text, Domain: DomainLine{ID: d.ID, State: orText(d.State, DomainUnrecognised), Title: d.Title, Place: d.Place,
		From: d.From, Reason: d.Reason, Changeable: true}}
	if len(c.in.Cannot) > 0 {
		a.Honesty = checkedFold(c.in.Cannot[0], nil)
	}
	var all []string
	for _, t := range c.in.Tables {
		all = append(all, plural(t.Noun, t.Rows)+" ("+count(t.Rows)+")")
		if t.Name != c.main.Name {
			a.Tables = append(a.Tables, TableCount{Noun: plural(t.Noun, t.Rows), Rows: t.Rows})
		}
	}
	a.Fold = checkedFold("The tables: "+joinAnd(all)+".", nil)
	return a
}

// newToItem is a fold text that tells more than its item: a fold of under 3 words, or one the item already says, is none.
func newToItem(fold, item string) string {
	if wordCount(fold) < minFoldWords || strings.Contains(strings.ToLower(item), strings.ToLower(fold)) {
		return ""
	}
	return fold
}

// checkedFold is a fold text when it passes the checks a visible text passes, else nothing.
func checkedFold(text string, f *Fact) string {
	if text == "" {
		return ""
	}
	var cited []*Fact
	if f != nil {
		cited = []*Fact{{Keep: f.Keep, Source: f.Source, Strength: f.Strength}}
	}
	low := strings.ToLower(text)
	if idWord.MatchString(text) || causeWords.MatchString(withoutKept(low, cited)) && (f == nil || f.Strength != StrengthProven) {
		return ""
	}
	if _, found := personal.FindInText(text); found {
		return ""
	}
	return text
}

func sourceRef(s *Source) *SourceRef {
	if s == nil {
		return nil
	}
	return &SourceRef{URL: s.URL, Read: s.Read, Title: s.Title, Quote: s.Quote}
}

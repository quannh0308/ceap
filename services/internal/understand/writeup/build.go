package writeup

import (
	"slices"
	"strings"
)

// practiceScore is a practice check that set its practice's state: the top rank weight and 0.5 for setting it.
const practiceScore = 1.5

var finderMetric = map[string]string{"changes": "volume"}

// volumeStories count how much data there is, such as how many kinds of reading a station keeps; they stay in the
// evidence and never fill Learnt.
var volumeStories = map[string]bool{"kinds": true}

// learntFacts builds a fact from each story statement, answered question, judged finding, model and practice that set
// its state. A practice takes over the answer its check reads, so one record backs one fact.
func learntFacts(in *Inputs) []Fact {
	var out []Fact
	used := map[string]bool{}
	for i := range in.Practices {
		if f, ok := practiceFact(in, &in.Practices[i]); ok {
			used[f.Key] = true
			out = append(out, f)
		}
	}
	for i, s := range in.Story {
		if volumeStories[s.ID] {
			continue
		}
		f := newFact("story:"+s.ID, "story", SectionLearnt, s.Text)
		f.Metric, f.Link, f.ReadAs = s.ID, linkOr(s.Link, "#story"), asides(s.Text)
		f.Score = rankWeight(i+1) + effectSize(f.Text)
		leadStory(&f, s)
		out = append(out, f)
	}
	out = append(out, warningFacts(in)...)
	for i := range in.Asked {
		if !used["asked:"+in.Asked[i].ID] && !testStatus(&in.Asked[i]) {
			out = append(out, answerFact(&in.Asked[i]))
		}
	}
	for _, x := range in.Findings {
		if x.Passed && !holidayWeek(x.Text) {
			out = append(out, findingFact(x))
		}
	}
	for _, m := range in.Models {
		out = append(out, modelFact(m))
	}
	out = append(out, measuredFacts(in)...)
	for i := range out {
		out[i].Score += goalBonus(in.Goals, out[i].Metric)
	}
	return out
}

// testStatus is an answer that waits on a test the data cannot run yet: a plan status, not something learnt, so it
// stays under its action's next rung.
func testStatus(a *Answer) bool {
	return a.Readiness == "needs_test" || a.Readiness == "needs_enrichment"
}

func answerFact(a *Answer) Fact {
	f := newFact("asked:"+a.ID, "answer", SectionLearnt, a.Text)
	if auc, ok := a.Numbers["auc"]; ok && aucLine(auc) != "" {
		f.Text += " " + aucLine(auc)
	}
	f.Metric, f.Strength, f.ReadAs, f.Link = metricOf(a), strengthOr(a.Strength), a.Formula, linkOr(a.Link, "#asked/"+a.ID)
	f.Score = rankWeight(a.Rank) + effectSize(f.Text)
	return f
}

func findingFact(x Finding) Fact {
	f := newFact("finding:"+x.Finder, "finding", SectionLearnt, x.Text)
	f.Metric, f.Strength, f.Link = x.Finder, StrengthModel, linkOr(x.Link, "#findings")
	if m, ok := finderMetric[x.Finder]; ok {
		f.Metric = m
	}
	f.Score = 0.5 + effectSize(f.Text)
	return f
}

func modelFact(m Model) Fact {
	f := newFact("model:"+m.Name, "model", SectionLearnt, "The "+m.Noun+" model scores AUC "+fmtAUC(m.AUC)+" on held-out rows.")
	if line := aucLine(m.AUC); line != "" {
		f.Text += " " + line
	}
	f.Metric, f.Strength, f.Link, f.Score = "model", StrengthModel, linkOr(m.Link, "#models"), 0.5
	return f
}

// practiceFact is the check that set a practice's data state, with the practice's state and source.
func practiceFact(in *Inputs, p *Practice) (Fact, bool) {
	i := slices.IndexFunc(p.Checks, func(c PracticeCheck) bool { return resultSets(c.Result, p.Data) })
	if i < 0 {
		return Fact{}, false
	}
	c := p.Checks[i]
	text, key, strength := c.Text, "practice:"+p.ID+":"+c.ID, StrengthObserved
	if j := slices.IndexFunc(in.Asked, func(a Answer) bool { return a.ID == c.Answer }); j >= 0 && c.Answer != "" {
		a := in.Asked[j]
		text, key, strength = orText(text, a.Text), "asked:"+a.ID, strengthOr(a.Strength)
	}
	if text == "" {
		return Fact{}, false
	}
	f := newFact(key, "practice", SectionLearnt, text)
	f.Metric, f.Strength, f.Source, f.Link = "practice:"+p.ID, strength, p.Source, "#practice/"+p.ID
	f.Practice = &PracticeState{Data: p.Data, Setter: p.Setter, SetterName: p.SetterName}
	f.ReadAs = practiceFold(in, p)
	f.Score = practiceScore
	return f, true
}

func resultSets(result, data string) bool {
	switch data {
	case DataInForce:
		return result == DataInForce
	case DataAgainst, DataAgrees:
		return result == data
	}
	return false
}

// practiceFold says each check of a practice and its result, after the practice's source.
func practiceFold(in *Inputs, p *Practice) string {
	var parts []string
	switch {
	case p.Source != nil && p.Source.Quote != "" && p.Data == DataInForce && p.SetterName != "":
		parts = append(parts, p.Title+" ("+p.SetterName+": "+sourceName(p.Source)+", \""+p.Source.Quote+"\").")
	case p.Source != nil && p.Source.Quote != "":
		parts = append(parts, p.Title+" ("+StrengthWords[StrengthIndustry]+": "+sourceName(p.Source)+", \""+p.Source.Quote+"\").")
	}
	for _, c := range p.Checks {
		text := c.Text
		if j := slices.IndexFunc(in.Asked, func(a Answer) bool { return a.ID == c.Answer }); text == "" && j >= 0 {
			text, _, _ = baseText(in.Asked[j].Text)
		}
		if text != "" {
			parts = append(parts, text+" "+resultWords[c.Result]+".")
		}
	}
	return strings.Join(parts, " ")
}

func sourceName(s *Source) string { return orText(s.Title, s.URL) }

var resultWords = map[string]string{DataInForce: "In force", DataAgrees: "Agrees", DataAgainst: "Against", "says_nothing": "Says nothing", "failed": "Did not run"}

// StrengthWords are the labels a fact's strength shows as.
var StrengthWords = map[string]string{StrengthObserved: "observed", StrengthModel: "model checked", StrengthChange: "estimated from a change",
	StrengthProven: "proven by test", StrengthIndustry: "industry source"}

func asides(text string) string {
	var out []string
	for _, m := range plainAside.FindAllString(text, -1) {
		out = append(out, strings.Trim(strings.TrimSpace(m), "()"))
	}
	return strings.Join(out, "; ")
}

func metricOf(a *Answer) string {
	if a.Metric != "" {
		return a.Metric
	}
	return a.ID
}

func goalBonus(goals []string, metric string) float64 {
	for _, g := range goals {
		if len(metric) >= 3 && strings.Contains(strings.ToLower(g), strings.ToLower(metric)) {
			return 0.3
		}
	}
	return 0
}

func strengthOr(s string) string {
	if _, ok := StrengthWords[s]; ok {
		return s
	}
	return StrengthObserved
}

func linkOr(link, fallback string) string { return orText(link, fallback) }

func orText(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

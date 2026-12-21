package dataset

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

type SchemaStatus string

const (
	SchemaNone       SchemaStatus = "NONE"
	SchemaProposed   SchemaStatus = "PROPOSED"
	SchemaNeedsInput SchemaStatus = "NEEDS_INPUT"
	SchemaConfirmed  SchemaStatus = "CONFIRMED"
)

const (
	SourceLLM      = "llm"
	SourceRules    = "rules"
	SourcePrevious = "previous"
	SourceUser     = "user"
	MaxKeyColumns  = 2
)

type Schema struct {
	Status       SchemaStatus
	Source       string
	EntityKey    []string
	TimeColumn   string
	PIIColumns   []string
	Personal     []personal.Finding
	Meanings     map[string]string
	Reasons      []string
	Summary      string
	About        []string
	GoodFor      []string
	RowNoun      string
	SuggestedKey []string
	ConfirmedBy  string
	ConfirmedAt  time.Time
}

type RuleProposal struct {
	Columns      []ColumnProfile
	Keys         []Candidate
	Times        []Candidate
	PII          []PIIHit
	SuggestedKey []string
}

func BuildRuleProposal(cols []ColumnProfile, s Sample) RuleProposal {
	hits := DetectPIIColumns(cols, s)
	pii := make([]string, len(hits))
	for i, h := range hits {
		pii[i] = h.Column
	}
	r := RuleProposal{Columns: cols, Keys: DetectKeyCandidates(cols, pii), Times: DetectTimeCandidates(cols), PII: hits}
	if len(r.Keys) == 0 {
		r.SuggestedKey = SuggestKeyPair(cols)
	}
	return r
}

func (r RuleProposal) hasColumn(name string) bool {
	return slices.ContainsFunc(r.Columns, func(c ColumnProfile) bool { return c.Name == name })
}

func MergeProposal(rules RuleProposal, labels llm.SchemaLabels, ok bool) Schema {
	s := Schema{Status: SchemaProposed, Source: SourceRules, Meanings: map[string]string{}}
	for _, h := range rules.PII {
		if personLevel(rules.Columns, h.Column) {
			s.PIIColumns = appendUnique(s.PIIColumns, h.Column)
		}
	}
	if ok {
		s.Source = SourceLLM
		s.Reasons = slices.Clone(labels.Reasons)
		s.Summary = labels.Summary
		s.About, s.GoodFor, s.RowNoun = slices.Clone(labels.Story.About), slices.Clone(labels.Story.GoodFor), labels.Story.RowNoun
		mergeLabels(&s, rules, labels)
	}
	s.EntityKey = chooseEntityKey(rules, labels.EntityKey, &s)
	s.TimeColumn = chooseTimeColumn(rules, labels.TimeColumn, &s)
	if len(rules.Keys) == 0 {
		s.Status, s.EntityKey, s.SuggestedKey = SchemaNeedsInput, nil, slices.Clone(rules.SuggestedKey)
		s.Reasons = append(s.Reasons, "no column is a key candidate; confirm a key")
	}
	return s
}

func mergeLabels(s *Schema, rules RuleProposal, labels llm.SchemaLabels) {
	for _, name := range labels.PIIColumns {
		if rules.hasColumn(name) && personLevel(rules.Columns, name) {
			s.PIIColumns = appendUnique(s.PIIColumns, name)
		}
	}
	for name, meaning := range labels.Meanings {
		if text := llm.CleanText(meaning, llm.MaxMeaningLength); rules.hasColumn(name) && text != "" {
			s.Meanings[name] = text
		}
	}
}

// personLevel says whether a tagged column can be personal data: a hashed column is, unless its hashes hold a flag's or
// a category's few values, as an older rule hashed a senior citizen flag; any other, matched by its name, its values or
// the language model, needs a name that names no thing, place, measure or time, and more values than a flag or a
// category. A merchant id whose numbers pass the card check is still a merchant's.
func personLevel(cols []ColumnProfile, name string) bool {
	i := slices.IndexFunc(cols, func(c ColumnProfile) bool { return c.Name == name })
	if strings.HasSuffix(name, HashSuffix) {
		return i < 0 || !hashedFlag(cols[i])
	}
	if i < 0 {
		return false
	}
	c := &cols[i]
	rows := c.NonNullCount
	if rows == 0 {
		rows = c.RowCount - c.NullCount
	}
	return personal.PersonLevel(name, c.DistinctCount, rows)
}

// RevisePersonal drops the personal tags of a reading CEAP accepted on its own that the current rules do not keep,
// so a flag, a category or a length tagged by an older rule stops reading as personal. A person's confirm stays.
func RevisePersonal(s Schema, cols []ColumnProfile) (Schema, bool) {
	if !s.AcceptedByCEAP() || len(s.PIIColumns) == 0 || len(cols) == 0 {
		return s, false
	}
	kept := slices.DeleteFunc(slices.Clone(s.PIIColumns), func(name string) bool { return !personLevel(cols, name) })
	if len(kept) == len(s.PIIColumns) {
		return s, false
	}
	out := s
	out.PIIColumns = kept
	out.Personal = keepConfirmedPersonal(s.Personal, kept)
	out.Meanings = maps.Clone(s.Meanings)
	for _, name := range s.PIIColumns {
		if i := slices.IndexFunc(cols, func(c ColumnProfile) bool { return c.Name == name }); i >= 0 && !slices.Contains(kept, name) && hashedFlag(cols[i]) {
			if out.Meanings == nil {
				out.Meanings = map[string]string{}
			}
			out.Meanings[name] = strings.ReplaceAll(strings.TrimSuffix(name, HashSuffix), "_", " ") +
				": a flag an older rule hid at load, so it holds a code for each of its values; the next load keeps the values."
		}
	}
	return out, true
}

func hashedFlag(c ColumnProfile) bool {
	rows := c.NonNullCount
	if rows == 0 {
		rows = c.RowCount - c.NullCount
	}
	return strings.HasSuffix(c.Name, HashSuffix) && !personal.PersonLevel(strings.TrimSuffix(c.Name, HashSuffix), c.DistinctCount, rows)
}

func chooseEntityKey(rules RuleProposal, proposed []string, s *Schema) []string {
	isKey := func(name string) bool {
		return slices.ContainsFunc(rules.Keys, func(c Candidate) bool { return c.Column == name })
	}
	valid := len(proposed) >= 1 && len(proposed) <= MaxKeyColumns && !slices.ContainsFunc(proposed, func(n string) bool { return !isKey(n) })
	if valid && s.Source == SourceLLM {
		return slices.Clone(proposed)
	}
	if len(rules.Keys) == 0 {
		return nil
	}
	if s.Source == SourceLLM {
		s.Reasons = append(s.Reasons, "the proposed entity key failed the key rules; used "+rules.Keys[0].Column)
	}
	return []string{rules.Keys[0].Column}
}

func chooseTimeColumn(rules RuleProposal, proposed string, s *Schema) string {
	isTime := slices.ContainsFunc(rules.Times, func(c Candidate) bool { return c.Column == proposed })
	if isTime && s.Source == SourceLLM {
		return proposed
	}
	if len(rules.Times) == 0 {
		return ""
	}
	if s.Source == SourceLLM {
		s.Reasons = append(s.Reasons, "the proposed time column failed the time rules; used "+rules.Times[0].Column)
	}
	return rules.Times[0].Column
}

func ReuseSchema(prev Schema, prevCols, cols []ColumnProfile) (next Schema, changed []string) {
	mapTypes := func(cs []ColumnProfile) map[string]string {
		m := map[string]string{}
		for n := range cs {
			c := &cs[n]
			m[c.Name] = c.Type
		}
		return m
	}
	before, after := mapTypes(prevCols), mapTypes(cols)
	used := slices.Concat(prev.EntityKey, prev.PIIColumns, slices.Collect(maps.Keys(prev.Meanings)))
	if prev.TimeColumn != "" {
		used = append(used, prev.TimeColumn)
	}
	for _, name := range used {
		if kind, ok := after[name]; !ok || kind != before[name] {
			changed = appendUnique(changed, name)
		}
	}
	if len(changed) > 0 {
		slices.Sort(changed)
		return Schema{}, changed
	}
	next = prev
	next.Status, next.Source, next.ConfirmedBy, next.ConfirmedAt = SchemaProposed, SourcePrevious, "", time.Time{}
	return next, nil
}

func appendUnique(list []string, name string) []string {
	if slices.Contains(list, name) {
		return list
	}
	return append(list, name)
}

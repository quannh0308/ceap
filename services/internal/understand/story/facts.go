package story

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

const (
	maxFactFindings = 5
	maxFactExamples = 6
)

var (
	numberPattern = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
	quotePattern  = regexp.MustCompile("(?:^|[^\\pL\\pN])['\"\u2018\u201c`]([^'\"\u2018\u2019\u201c\u201d`\n]{1,60})['\"\u2019\u201d`]")
	jsonString    = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	actionKinds   = []string{"ask", "auto_fill", "enrich", "fix", "hold", "route"}
)

type Facts struct {
	Rows         string        `json:"rows"`
	Columns      int           `json:"columns"`
	From         string        `json:"from,omitempty"`
	To           string        `json:"to,omitempty"`
	Key          []string      `json:"key,omitempty"`
	PersonalData []string      `json:"personalData,omitempty"`
	Distinct     []FactCount   `json:"distinct"`
	TopValues    []FactValues  `json:"topValues,omitempty"`
	Findings     []FactFinding `json:"findings,omitempty"`
	Apps         []string      `json:"apps,omitempty"`
	Uses         []string      `json:"uses"`
	ActionKinds  []string      `json:"actionKinds"`
}

type FactCount struct {
	Column string `json:"column"`
	Count  string `json:"count"`
}

type FactValues struct {
	Column string   `json:"column"`
	Values []string `json:"values"`
}

type FactFinding struct {
	Kind     string   `json:"kind"`
	Column   string   `json:"column"`
	Rows     string   `json:"rows"`
	Examples []string `json:"examples,omitempty"`
}

func BuildFacts(v dataset.Dataset, cols []dataset.ColumnProfile, pii []string, findings []check.Finding, apps []string, uses []check.Use) Facts {
	f := Facts{Rows: formatThousands(v.RowCount), Columns: len(cols), Key: slices.Clone(v.Schema.EntityKey),
		PersonalData: slices.Clone(pii), Apps: slices.Clone(apps), ActionKinds: actionKinds, Uses: []string{}}
	for _, u := range uses {
		f.Uses = append(f.Uses, u.Text)
	}
	if t := findTimeColumn(v, cols); t != nil && t.Min != nil && t.Max != nil {
		f.From, _ = parseMonth(*t.Min)
		f.To, _ = parseMonth(*t.Max)
	}
	for i := range cols {
		c := &cols[i]
		f.Distinct = append(f.Distinct, FactCount{Column: c.Name, Count: formatThousands(c.DistinctCount)})
		if c.Masked || slices.Contains(pii, c.Name) || c.DistinctCount > llm.MaxSafeDistinct || c.Type != "string" {
			continue
		}
		f.TopValues = append(f.TopValues, FactValues{Column: c.Name, Values: readTopValues(c.TopValues, 5)})
	}
	failing := check.SelectFailing(findings)
	for i := range failing[:min(len(failing), maxFactFindings)] {
		x := &failing[i]
		f.Findings = append(f.Findings, FactFinding{Kind: x.Kind, Column: x.Column, Rows: formatThousands(x.Failing),
			Examples: readExamples(x, pii)})
	}
	return f
}

func readExamples(f *check.Finding, pii []string) []string {
	var out []string
	if slices.Contains(pii, f.Column) {
		return nil
	}
	for _, ex := range f.Examples {
		value := ex[f.Column]
		if value != "" && !slices.Contains(out, value) && len(out) < maxFactExamples {
			out = append(out, value)
		}
	}
	return out
}

func findTimeColumn(v dataset.Dataset, cols []dataset.ColumnProfile) *dataset.ColumnProfile {
	if c := findColumn(cols, v.Schema.TimeColumn); c != nil {
		return c
	}
	for i := range cols {
		if cols[i].Type == "timestamp" || cols[i].Type == "date" {
			return &cols[i]
		}
	}
	return nil
}

func readTopValues(in []dataset.TopValue, n int) []string {
	var out []string
	for _, t := range in[:min(n, len(in))] {
		out = append(out, t.Value)
	}
	return out
}

func IsGrounded(text string, allowed map[string]bool) bool {
	for _, n := range numberPattern.FindAllString(text, -1) {
		if !allowed[strings.TrimRight(strings.ReplaceAll(n, ",", ""), ".")] {
			return false
		}
	}
	return true
}

func CollectNumbers(texts ...string) map[string]bool {
	out := map[string]bool{}
	for _, t := range texts {
		for _, n := range numberPattern.FindAllString(t, -1) {
			out[strings.TrimRight(strings.ReplaceAll(n, ",", ""), ".")] = true
		}
	}
	return out
}

func CollectValues(factsText string) map[string]bool {
	out := map[string]bool{}
	for _, m := range jsonString.FindAllStringSubmatch(factsText, -1) {
		out[normalizeValue(m[1])] = true
	}
	return out
}

func IsQuoteGrounded(text string, values map[string]bool) bool {
	for _, m := range quotePattern.FindAllStringSubmatch(text, -1) {
		if !values[normalizeValue(m[1])] {
			return false
		}
	}
	return true
}

func normalizeValue(v string) string {
	return strings.TrimSpace(strings.ToLower(strings.ReplaceAll(v, "_", " ")))
}

func GroundStory(s *dataset.Schema, factsText string) {
	numbers, values := CollectNumbers(factsText), CollectValues(factsText)
	fits := func(p string) bool { return IsGrounded(p, numbers) && IsQuoteGrounded(p, values) }
	if slices.ContainsFunc(s.About, func(p string) bool { return !fits(p) }) || !fits(s.Summary) {
		s.About, s.Summary = nil, ""
		s.Reasons = append(s.Reasons, "the story used a number or a value that is not in the facts; CEAP wrote the facts instead")
	}
	s.GoodFor = slices.DeleteFunc(slices.Clone(s.GoodFor), func(p string) bool { return !fits(p) })
}

func (d ProposeDeps) readFindings(ctx context.Context, v dataset.Dataset) []check.Finding {
	if d.Findings == nil {
		return nil
	}
	found, err := d.Findings.ListFindings(ctx, v.ID, v.Version)
	if err != nil {
		d.Logger.WarnContext(ctx, "read findings for facts", "dataset", v.ID, "error", err)
		return nil
	}
	return found
}

func (d ProposeDeps) saveProposedChecks(ctx context.Context, v dataset.Dataset, cols []dataset.ColumnProfile, findings []check.Finding, proposed []llm.ProposedCheck) {
	if d.Checks == nil || len(proposed) == 0 {
		return
	}
	names := make([]string, len(cols))
	for i := range cols {
		names[i] = cols[i].Name
	}
	in := make([]check.Proposal, len(proposed))
	for i, p := range proposed {
		in[i] = check.Proposal{Kind: p.Kind, Column: p.Column, Rule: p.Rule, Explain: p.Explain}
	}
	kept, dropped := check.ValidateProposals(in, names)
	kept, filtered := d.measureChecks(ctx, v, cols, findings, kept)
	for _, reason := range append(dropped, filtered...) {
		d.Logger.InfoContext(ctx, "proposed check dropped", "dataset", v.ID, "reason", reason)
	}
	existing, err := d.Checks.ListChecks(ctx, v.ID)
	if err != nil {
		d.Logger.WarnContext(ctx, "list checks", "dataset", v.ID, "error", err)
		return
	}
	fresh := append(check.MergeProposed(existing, kept), check.SelectUseless(existing, ReadBounds(cols), findings)...)
	for i := range fresh {
		if err := d.Checks.PutCheck(ctx, v.ID, fresh[i]); err != nil {
			d.Logger.WarnContext(ctx, "put proposed check", "dataset", v.ID, "error", err)
		}
	}
}

func (d ProposeDeps) measureChecks(ctx context.Context, v dataset.Dataset, cols []dataset.ColumnProfile, findings []check.Finding, kept []check.Check) (useful []check.Check, dropped []string) {
	if d.Counter == nil || len(kept) == 0 {
		return kept, nil
	}
	rules := make([]string, len(kept))
	for i := range kept {
		rules[i] = kept[i].Rule
	}
	rows, matches, err := d.Counter.CountMatches(ctx, v, rules)
	if err != nil {
		d.Logger.WarnContext(ctx, "count proposed checks", "dataset", v.ID, "error", err)
		return nil, []string{"the proposed checks could not be measured"}
	}
	return check.FilterUseful(kept, check.Measure{Matches: matches, Rows: rows, Bounds: ReadBounds(cols), Findings: findings})
}

func ReadBounds(cols []dataset.ColumnProfile) map[string]check.Bounds {
	out := map[string]check.Bounds{}
	for i := range cols {
		c := &cols[i]
		if c.Min == nil || c.Max == nil {
			continue
		}
		lo, errLo := strconv.ParseFloat(*c.Min, 64)
		hi, errHi := strconv.ParseFloat(*c.Max, 64)
		if errLo == nil && errHi == nil {
			out[c.Name] = check.Bounds{Min: lo, Max: hi}
		}
	}
	return out
}

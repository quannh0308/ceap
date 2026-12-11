package dataset

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/check"
	"github.com/quannh0308/ceap/services/internal/llm"
)

const maxFactFindings = 5

var (
	numberPattern = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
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
	Kind   string `json:"kind"`
	Column string `json:"column"`
	Rows   string `json:"rows"`
}

func BuildFacts(v Dataset, cols []ColumnProfile, pii []string, findings []check.Finding, apps []string) Facts {
	f := Facts{Rows: formatThousands(v.RowCount), Columns: len(cols), Key: slices.Clone(v.Schema.EntityKey),
		PersonalData: slices.Clone(pii), Apps: slices.Clone(apps), ActionKinds: actionKinds}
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
		f.Findings = append(f.Findings, FactFinding{Kind: x.Kind, Column: x.Column, Rows: formatThousands(x.Failing)})
	}
	return f
}

func findTimeColumn(v Dataset, cols []ColumnProfile) *ColumnProfile {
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

func readTopValues(in []TopValue, n int) []string {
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

func GroundStory(s *Schema, factsText string) {
	allowed := CollectNumbers(factsText)
	grounded := func(points []string) bool {
		return !slices.ContainsFunc(points, func(p string) bool { return !IsGrounded(p, allowed) })
	}
	if !grounded(s.About) || !IsGrounded(s.Summary, allowed) {
		s.About, s.Summary = nil, ""
		s.Reasons = append(s.Reasons, "the story used a number that is not in the facts; CEAP wrote the facts instead")
	}
	s.GoodFor = slices.DeleteFunc(slices.Clone(s.GoodFor), func(p string) bool { return !IsGrounded(p, allowed) })
}

func (d ProposeDeps) readFindings(ctx context.Context, v Dataset) []check.Finding {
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

func (d ProposeDeps) saveProposedChecks(ctx context.Context, id string, cols []ColumnProfile, proposed []llm.ProposedCheck) {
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
	for _, reason := range dropped {
		d.Logger.InfoContext(ctx, "proposed check dropped", "dataset", id, "reason", reason)
	}
	existing, err := d.Checks.ListChecks(ctx, id)
	if err != nil {
		d.Logger.WarnContext(ctx, "list checks", "dataset", id, "error", err)
		return
	}
	fresh := check.MergeProposed(existing, kept)
	for i := range fresh {
		if err := d.Checks.PutCheck(ctx, id, fresh[i]); err != nil {
			d.Logger.WarnContext(ctx, "put proposed check", "dataset", id, "error", err)
		}
	}
}

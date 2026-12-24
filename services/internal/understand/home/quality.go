package home

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	ingest "github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

const (
	FixSource    = "source"
	FixCustomers = "customers"
	FixCEAP      = "ceap"
	MaxIssues    = 5

	MinRequestShare = 0.001

	SeverityHigh   = "high"
	SeverityMedium = "medium"
	SeverityLow    = "low"
)

var (
	customerFilled = regexp.MustCompile(`review|comment|score|answer|rating`)
	freeText       = regexp.MustCompile(`comment|title|message|description|note|text`)
	severityRank   = map[string]int{SeverityHigh: 0, SeverityMedium: 1, SeverityLow: 2}
	ceapChecks     = map[string]string{"unique_key": "Repeated keys", "relation": "Rows with no matching row in a linked table", "anomaly": "Unusual records"}
	rolePrefixes   = map[string]string{RoleOrders: "order_", RoleProducts: "product_", RoleCustomers: "customer_", RoleReviews: "review_"}
)

// Issue is one quality problem of the family with who can fix it.
type Issue struct {
	ID, Label, Dataset, Column string
	Count, Of                  int64
	Unit                       string
	Share                      float64
	FixBy                      string
	ActionID                   string
	Severity                   string
	// Expected says why the blanks are by design; such an issue asks for no data.
	Expected string `json:",omitempty"`
}

func unitOf(f Family, m Member) string { return Plural(f.Noun(m.Dataset)) }

func (f Family) hasRole(dataset, column string) bool {
	for _, t := range f.Tags {
		if t.Dataset == dataset && t.Column == column {
			return t.Role != "other"
		}
	}
	return false
}

func FindIssues(f Family, r *Rollup, findings map[string][]check.Finding) []Issue {
	var out []Issue
	for _, m := range f.Members {
		from := len(out)
		out = append(out, findEmpty(f, m)...)
		out = append(out, convertFindings(f, m, findings[m.Dataset])...)
		for i := from; i < len(out); i++ {
			if out[i].Column == "" {
				out[i].Label = tableLabel(out[i].Label, out[i].Unit)
				continue
			}
			out[i].Label = namedLabel(memberColumn(m, out[i].Column), out[i].Label)
		}
	}
	if r != nil && r.Status != "" && r.Rows > 0 {
		out = append(out, rollupIssues(*r)...)
	}
	rankIssues(out)
	return out
}

// rankIssues puts the open issues first, by severity then size, and the blanks by design last: they need no fix.
func rankIssues(out []Issue) {
	slices.SortStableFunc(out, func(a, b Issue) int {
		return cmp.Or(cmp.Compare(byDesign(a), byDesign(b)), cmp.Compare(severityRank[a.Severity], severityRank[b.Severity]), cmp.Compare(b.Count, a.Count))
	})
}

func byDesign(i Issue) int {
	if i.Expected != "" {
		return 1
	}
	return 0
}

// OpenIssues are the issues that need a fix: every issue but the blanks the source leaves by design.
func OpenIssues(issues []Issue) []Issue {
	return slices.DeleteFunc(slices.Clone(issues), func(i Issue) bool { return i.Expected != "" })
}

func (f Family) roleOf(dataset, column string) string {
	for _, t := range f.Tags {
		if t.Dataset == dataset && t.Column == column {
			return t.Role
		}
	}
	return ""
}

func rateSeverity(f Family, m Member, column string) string {
	name := plain(column)
	switch role := f.roleOf(m.Dataset, column); {
	case role == "text" || freeText.MatchString(name):
		return SeverityLow
	case slices.Contains(m.Key, column), contactName.MatchString(name), role == "key", role == "time", strings.HasSuffix(name, "id"):
		return SeverityHigh
	}
	return SeverityMedium
}

// HighShare is the least share of rows an issue must reach to rate high; a key or contact field empty on a handful of
// rows is a medium issue, not a high one.
const HighShare = 0.01

func scaleSeverity(severity string, share float64) string {
	if severity == SeverityHigh && share < HighShare {
		return SeverityMedium
	}
	return severity
}

func findEmpty(f Family, m Member) []Issue {
	var out []Issue
	for i := range m.Columns {
		c := &m.Columns[i]
		if c.Blanks() == 0 || m.Rows == 0 || !f.countsEmpty(m, c) || notCollected(*c) || f.meansNone(&m, c) {
			continue
		}
		blanks := c.Blanks()
		if e, ok := f.expectedEmpty(m.Dataset, *c, m.Rows); ok {
			out = append(out, Issue{ID: "empty:" + m.Dataset + ":" + c.Name, Label: e.Why, Dataset: m.Dataset, Column: c.Name, Count: blanks, Of: m.Rows,
				Unit: unitOf(f, m), Share: float64(blanks) / float64(m.Rows), FixBy: FixSource, Severity: SeverityLow, Expected: e.Why})
			continue
		}
		empty := blanks - min(f.rowsBefore(m.Dataset, c.Name), blanks)
		if float64(empty) <= MinRequestShare*float64(m.Rows) {
			if why, ok := f.emptyReason(m, c); ok && empty == blanks {
				out = append(out, Issue{ID: "empty:" + m.Dataset + ":" + c.Name, Label: "No " + memberColumn(m, c.Name), Dataset: m.Dataset, Column: c.Name,
					Count: empty, Of: m.Rows, Unit: unitOf(f, m), Share: float64(empty) / float64(m.Rows), FixBy: FixSource, Severity: SeverityLow, Expected: why})
			}
			continue
		}
		share := float64(empty) / float64(m.Rows)
		issue := Issue{ID: "empty:" + m.Dataset + ":" + c.Name, Label: "No " + memberColumn(m, c.Name), Dataset: m.Dataset, Column: c.Name,
			Count: empty, Of: m.Rows, Unit: unitOf(f, m), Share: share, FixBy: FixSource, Severity: scaleSeverity(rateSeverity(f, m, c.Name), share)}
		switch {
		case customerFilled.MatchString(plain(c.Name)):
			issue.FixBy = FixCustomers
		case issue.Share >= MinRequestShare:
			issue.ActionID = RequestAction(m.Dataset)
		}
		out = append(out, issue)
	}
	return out
}

// countsEmpty is whether a column's blanks are an issue: a column with a role, or any column empty on more than
// WideEmptyShare of its rows.
func (f Family) countsEmpty(m Member, c *ingest.ColumnProfile) bool {
	return f.hasRole(m.Dataset, c.Name) || float64(c.Blanks()) > WideEmptyShare*float64(m.Rows)
}

func convertFindings(f Family, m Member, findings []check.Finding) []Issue {
	var out []Issue
	for i := range findings {
		fd := &findings[i]
		label, ok := ceapChecks[fd.Kind]
		if !ok || fd.Failing == 0 || (fd.Kind == "unique_key" && fd.Column != "" && !check.NamesItsRow(fd.Column, m.Dataset, f.Noun(m.Dataset))) {
			continue
		}
		of := m.Rows
		if fd.Rows > 0 && fd.Rows < m.Rows {
			of, label = fd.Rows, label+", in a sample"
		}
		issue := Issue{ID: "check:" + m.Dataset + ":" + fd.CheckID, Label: label, Dataset: m.Dataset, Column: fd.Column,
			Count: fd.Failing, Of: of, Unit: unitOf(f, m), Share: fd.Share, FixBy: FixCEAP, Severity: SeverityMedium}
		if m.Dataset == f.ID {
			issue.ActionID = ActionStatus
		}
		out = append(out, issue)
	}
	return out
}

func rollupIssues(r Rollup) []Issue {
	var out []Issue
	if n := r.Filters["no_review"]; n > 0 {
		out = append(out, Issue{ID: "rollup:no_review", Label: "No review", Dataset: r.Table, Count: n, Of: r.Rows, Unit: RoleProducts,
			Share: float64(n) / float64(r.Rows), FixBy: FixCustomers, ActionID: ActionReviews, Severity: SeverityMedium})
	}
	if n := r.Filters["few_photos"]; n > 0 {
		out = append(out, Issue{ID: "rollup:few_photos", Label: "1 photo or none", Dataset: r.Table, Count: n, Of: r.Rows, Unit: RoleProducts,
			Share: float64(n) / float64(r.Rows), FixBy: FixSource, Severity: SeverityMedium})
	}
	return out
}

func Completeness(f Family) float64 {
	var filled, cells int64
	for _, m := range f.Members {
		fl, c := countFilled(f, m)
		filled, cells = filled+fl, cells+c
	}
	if cells == 0 {
		return 1
	}
	return float64(filled) / float64(cells)
}

func words(col string) string { return strings.ReplaceAll(col, "_", " ") }

// namedLabel is an issue's text with its column named, for any check that wrote it, so issues on different columns
// never read the same: a label that does not name its column reads after it, "Ratecode id: empty when passenger
// count is not set".
func namedLabel(column, label string) string {
	if column == "" || strings.Contains(strings.ToLower(label), strings.ToLower(column)) {
		return label
	}
	name := strings.ToUpper(column[:1]) + column[1:]
	if label == "" {
		return name
	}
	return name + ": " + strings.ToLower(label[:1]) + label[1:]
}

// tableLabel is the text of an issue on a whole table, with the table named by its own row noun, so issues of one
// check on different tables never read the same: "Unusual records among transactions".
func tableLabel(label, unit string) string {
	if unit == "" || strings.Contains(strings.ToLower(label), strings.ToLower(unit)) {
		return label
	}
	head, rest, _ := strings.Cut(label, ",")
	if rest != "" {
		rest = "," + rest
	}
	return head + " among " + unit + rest
}

func labelColumn(role, col string) string {
	name := strings.ToLower(col)
	if p := rolePrefixes[role]; strings.HasPrefix(name, p) && len(name) > len(p) {
		col = col[len(p):]
	}
	return strings.ReplaceAll(words(col), "lenght", "length") //nolint:misspell // the public dataset spells its columns this way
}

func RequestAction(dataset string) string { return "request-" + dataset }

// SourceRequest is one data request to a table's owner: the empty columns worth asking for, largest first.
type SourceRequest struct {
	Dataset, Role, Unit string
	Rows                int64
	Columns             []Issue
}

func GroupRequests(f Family, issues []Issue) []SourceRequest {
	var out []SourceRequest
	for i := range issues {
		is := issues[i]
		if is.FixBy != FixSource || is.ActionID == "" || is.Column == "" {
			continue
		}
		at := slices.IndexFunc(out, func(r SourceRequest) bool { return r.Dataset == is.Dataset })
		if at < 0 {
			m := f.member(is.Dataset)
			out = append(out, SourceRequest{Dataset: is.Dataset, Role: m.Role, Unit: is.Unit, Rows: m.Rows})
			at = len(out) - 1
		}
		out[at].Columns = append(out[at].Columns, is)
	}
	return out
}

func PlanRequests(f Family) []SourceRequest {
	var issues []Issue
	for _, m := range f.Members {
		issues = append(issues, findEmpty(f, m)...)
	}
	slices.SortStableFunc(issues, func(a, b Issue) int { return cmp.Compare(b.Count, a.Count) })
	return GroupRequests(f, issues)
}

func formatCount(n int64) string { return need.FormatCount(n) }

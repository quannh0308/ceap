package home

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/check"
	"github.com/quannh0308/ceap/services/internal/need"
)

const (
	FixSource    = "source"
	FixCustomers = "customers"
	FixCEAP      = "ceap"
	MaxIssues    = 5
)

var (
	customerFilled = regexp.MustCompile(`review|comment|score|photo|answer|rating`)
	ceapChecks     = map[string]string{"unique_key": "Repeated keys", "relation": "Values that contradict each other", "anomaly": "Unusual records"}
)

// Issue is one quality problem of the family with who can fix it.
type Issue struct {
	ID, Label, Dataset, Column string
	Count                      int64
	Unit                       string
	Share                      float64
	FixBy                      string
	ActionID                   string
}

func unitOf(role string) string {
	switch role {
	case RoleOrders, RoleProducts, RoleCustomers, RoleReviews:
		return role
	case RoleLines:
		return "order lines"
	}
	return "rows"
}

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
		out = append(out, findEmpty(f, m)...)
		out = append(out, convertFindings(m, findings[m.Dataset])...)
	}
	if r != nil && r.Status != "" && r.Rows > 0 {
		out = append(out, rollupIssues(*r)...)
	}
	slices.SortStableFunc(out, func(a, b Issue) int { return cmp.Compare(b.Count, a.Count) })
	return out
}

func findEmpty(f Family, m Member) []Issue {
	var out []Issue
	for i := range m.Columns {
		c := &m.Columns[i]
		if c.NullCount == 0 || m.Rows == 0 || !f.hasRole(m.Dataset, c.Name) {
			continue
		}
		issue := Issue{ID: "empty:" + m.Dataset + ":" + c.Name, Label: "No " + words(c.Name), Dataset: m.Dataset, Column: c.Name,
			Count: c.NullCount, Unit: unitOf(m.Role), Share: float64(c.NullCount) / float64(m.Rows), FixBy: FixSource}
		if customerFilled.MatchString(plain(c.Name)) {
			issue.FixBy = FixCustomers
		} else {
			issue.ActionID = RequestAction(c.Name)
		}
		out = append(out, issue)
	}
	return out
}

func convertFindings(m Member, findings []check.Finding) []Issue {
	var out []Issue
	for i := range findings {
		fd := &findings[i]
		label, ok := ceapChecks[fd.Kind]
		if !ok || fd.Failing == 0 {
			continue
		}
		out = append(out, Issue{ID: "check:" + m.Dataset + ":" + fd.CheckID, Label: label, Dataset: m.Dataset, Column: fd.Column,
			Count: fd.Failing, Unit: unitOf(m.Role), Share: fd.Share, FixBy: FixCEAP, ActionID: ActionStatus})
	}
	return out
}

func rollupIssues(r Rollup) []Issue {
	var out []Issue
	if n := r.Filters["no_review"]; n > 0 {
		out = append(out, Issue{ID: "rollup:no_review", Label: "No review", Dataset: r.Table, Count: n, Unit: RoleProducts,
			Share: float64(n) / float64(r.Rows), FixBy: FixCustomers, ActionID: ActionReviews})
	}
	if n := r.Filters["few_photos"]; n > 0 {
		out = append(out, Issue{ID: "rollup:few_photos", Label: "1 photo or none", Dataset: r.Table, Count: n, Unit: RoleProducts,
			Share: float64(n) / float64(r.Rows), FixBy: FixCustomers, ActionID: ActionPhotos})
	}
	return out
}

func Completeness(f Family) float64 {
	var filled, cells int64
	for _, m := range f.Members {
		for i := range m.Columns {
			c := &m.Columns[i]
			if f.hasRole(m.Dataset, c.Name) && m.Rows > 0 {
				filled, cells = filled+m.Rows-c.NullCount, cells+m.Rows
			}
		}
	}
	if cells == 0 {
		return 1
	}
	return float64(filled) / float64(cells)
}

func words(col string) string { return strings.ReplaceAll(col, "_", " ") }

func RequestAction(column string) string { return "request-" + column }

func formatCount(n int64) string { return need.FormatCount(n) }

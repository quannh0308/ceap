package brief

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/need"
)

// BuildCheckSQL builds the pinned query a definition claim's template runs, or "" when it has none.
func BuildCheckSQL(f home.Family, c Claim) (string, error) {
	t := f.Table(c.Table)
	switch c.Template {
	case TemplateIdentity:
		against := "count(*)"
		if c.Against != "" {
			against = "count(DISTINCT CAST(" + business.Quote(c.Against) + " AS varchar))"
		}
		return fmt.Sprintf("SELECT count(*), count(DISTINCT CAST(%s AS varchar)), %s FROM %s a", business.Quote(c.Column), against, business.Pin(t)), nil
	case TemplateRule:
		cols := columnNames(t)
		if err := check.ValidateRule(c.Condition, cols); err != nil {
			return "", fmt.Errorf("claim condition: %w", err)
		}
		scope := "true"
		if strings.TrimSpace(c.Scope) != "" {
			if err := check.ValidateRule(c.Scope, cols); err != nil {
				return "", fmt.Errorf("claim scope: %w", err)
			}
			scope = c.Scope
		}
		return fmt.Sprintf("SELECT count(*), sum(CASE WHEN (%s) THEN 0 ELSE 1 END) FROM %s a WHERE (%s)", c.Condition, business.Pin(t), scope), nil
	}
	return "", nil
}

// CheckDefinition runs a definition claim's pinned check and reads its numbers into a verdict.
func CheckDefinition(ctx context.Context, q readout.QueryRunner, f home.Family, c Claim) Check {
	sql, err := BuildCheckSQL(f, c)
	if err != nil {
		return Check{Result: CannotTest, Template: c.Template, Detail: "the condition is not one CEAP can run: " + err.Error(), Numbers: []Measured{}}
	}
	if sql == "" {
		return Check{Result: CannotTest, Template: TemplateNone, Detail: "no check template fits this statement", Numbers: []Measured{}}
	}
	rows, err := q.RunQuery(ctx, sql, nil)
	if err != nil {
		return Check{Result: CannotTest, Template: c.Template, Detail: "the check query failed: " + err.Error(), Numbers: []Measured{}, SQL: sql}
	}
	nums, ok := readNumbers(rows)
	if !ok {
		return Check{Result: CannotTest, Template: c.Template, Detail: "the check query returned no numbers", Numbers: []Measured{}, SQL: sql}
	}
	out := judge(c, nums)
	out.SQL = sql
	return out
}

func judge(c Claim, n []float64) Check {
	if c.Template == TemplateIdentity && len(n) >= 3 {
		return judgeIdentity(c, n[0], n[1], n[2])
	}
	if len(n) < 2 {
		return Check{Result: CannotTest, Template: c.Template, Detail: "the check query returned too few numbers", Numbers: []Measured{}}
	}
	rows, broken := n[0], n[1]
	out := Check{Template: TemplateRule, Numbers: []Measured{{Name: "rows", Value: rows}, {Name: "breaking", Value: broken}}}
	switch {
	case rows == 0:
		out.Result, out.Detail = CannotTest, "no row is in the claim's scope"
	case broken == 0:
		out.Result, out.Detail = Confirmed, fmt.Sprintf("holds on all %s rows", count(rows))
	default:
		out.Result = Contradicted
		out.Detail = fmt.Sprintf("does not hold on %s of %s rows (%s)", count(broken), count(rows), share(broken, rows))
	}
	return out
}

func judgeIdentity(c Claim, rows, ids, against float64) Check {
	what := "rows"
	if c.Against != "" {
		what = c.Against + " values"
	}
	out := Check{Template: TemplateIdentity, Numbers: []Measured{{Name: "rows", Value: rows}, {Name: c.Column, Value: ids}}}
	if c.Against != "" {
		out.Numbers = append(out.Numbers, Measured{Name: c.Against, Value: against})
	}
	switch {
	case ids == against:
		out.Result, out.Detail = Confirmed, fmt.Sprintf("%s %s values match %s %s one to one", count(ids), c.Column, count(against), what)
	case ids > against:
		out.Result = Contradicted
		out.Detail = fmt.Sprintf("%s %s values belong to %s %s, so one %s can have several %s values", count(ids), c.Column, count(against), what, strings.TrimSuffix(what, " values"), c.Column)
	default:
		out.Result = Contradicted
		out.Detail = fmt.Sprintf("only %s %s values for %s %s, so one %s value covers several", count(ids), c.Column, count(against), what, c.Column)
	}
	return out
}

func readNumbers(rows []readout.Row) ([]float64, bool) {
	if len(rows) == 0 {
		return nil, false
	}
	out := make([]float64, 0, len(rows[0]))
	for _, cell := range rows[0] {
		v, err := strconv.ParseFloat(strings.TrimSpace(cell), 64)
		if err != nil {
			v = 0
		}
		out = append(out, v)
	}
	return out, len(out) > 0
}

func columnNames(t business.Table) []string {
	out := make([]string, len(t.Columns))
	for i := range t.Columns {
		out[i] = t.Columns[i].Name
	}
	return out
}

func count(v float64) string { return need.FormatCount(int64(v)) }

func share(part, whole float64) string {
	if whole == 0 {
		return "0%"
	}
	return strconv.FormatFloat(part/whole*100, 'f', 1, 64) + "%"
}

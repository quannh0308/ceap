package business

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

const DrillRows = 10

// Drill is a drill-down query the language model proposed for a question.
// It runs only after a person accepts it.
type Drill struct {
	Dataset    string
	Filter     string
	GroupBy    string
	SQL        string
	Rows       [][]string
	AcceptedAt *time.Time
}

func drillTable(g Group, f *Fact) (Table, bool) {
	for _, t := range g.Tables {
		if t.Dataset == f.Dataset {
			return t, true
		}
	}
	for _, t := range g.Tables {
		if len(f.Columns) > 0 && strings.HasPrefix(f.Dataset, t.Dataset) {
			return t, true
		}
	}
	return Table{}, false
}

func columnNames(t Table) []string {
	out := make([]string, len(t.Columns))
	for i := range t.Columns {
		out[i] = t.Columns[i].Name
	}
	return out
}

func ProposeDrill(g Group, f *Fact, filter, groupBy string) *Drill {
	t, ok := drillTable(g, f)
	if !ok || filter == "" {
		return nil
	}
	sql, err := BuildDrillSQL(t, filter, strings.Trim(groupBy, `"`))
	if err != nil {
		return nil
	}
	return &Drill{Dataset: t.Dataset, Filter: filter, GroupBy: strings.Trim(groupBy, `"`), SQL: sql}
}

func BuildDrillSQL(t Table, filter, groupBy string) (string, error) {
	cols := columnNames(t)
	if err := check.ValidateRule(filter, cols); err != nil {
		return "", fmt.Errorf("drill filter: %w", err)
	}
	if !slices.Contains(cols, groupBy) || slices.Contains(t.notes().PII, groupBy) || personName.MatchString(plain(groupBy)) {
		return "", fmt.Errorf("drill group %q: %w", groupBy, check.ErrBadRule)
	}
	return fmt.Sprintf(`SELECT CAST(%s AS varchar), count(*) FROM %s a WHERE %s GROUP BY 1 ORDER BY 2 DESC LIMIT %d`,
		Quote(groupBy), Pin(t), filter, DrillRows), nil
}

package check

import (
	"context"
	"fmt"
	"sort"
	"strings"
)

const (
	SourceBuiltIn = "built_in"
	SourceLearned = "learned"
	KindRelation  = "relation"
)

type Finding struct {
	CheckID  string
	Kind     string
	Column   string
	Source   string
	Failing  int64
	Rows     int64
	Share    float64
	Examples []map[string]string
	Previous *int64
	Note     string
	Fillable *float64
	Tiers    map[string]int64
	Joined   string
	PinSQL   string
	// Reversed is how many more negatives the clean rules read as reversals, not errors; Failing leaves them out.
	Reversed int64
}

type FindingReader interface {
	ListFindings(ctx context.Context, datasetID string, version int) ([]Finding, error)
}

type Runner interface {
	StartChecks(ctx context.Context, datasetID string, version int) error
}

func SelectFailing(all []Finding) []Finding {
	out := make([]Finding, 0, len(all))
	for i := range all {
		if all[i].Failing > 0 || all[i].Note != "" {
			out = append(out, all[i])
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Failing != out[j].Failing {
			return out[i].Failing > out[j].Failing
		}
		return out[i].CheckID < out[j].CheckID
	})
	return out
}

func ExplainFinding(f Finding) string {
	if f.Note != "" {
		return f.Note
	}
	rows := formatCount(f.Failing)
	col := f.Column
	text := ""
	switch f.Kind {
	case "not_empty":
		text = fmt.Sprintf("%s rows have no %s.", rows, humanName(col))
	case "unique_key":
		text = fmt.Sprintf("%s rows share their %s with another row, though it is meant to be unique.", rows, humanName(col))
	case "non_negative":
		text = fmt.Sprintf("%s rows have a negative %s.", rows, humanName(col))
	case "pattern":
		text = fmt.Sprintf("In %s rows, the %s is shaped unlike the other values.", rows, humanName(col))
	case "fresh":
		text = fmt.Sprintf("The newest %s did not move forward since the previous version.", humanName(col))
	case "anomaly":
		text = fmt.Sprintf("%s rows look unlike the rest of the data: their values together sit far from the usual ones.", rows)
	case "volume":
		text = fmt.Sprintf("%s rows fall on days with an unusual number of rows.", rows)
	case KindRelation:
		text = fmt.Sprintf("%s rows have no matching row in %s (matched on %s).", rows, f.Joined, humanName(col))
	default:
		text = fmt.Sprintf("%s rows break the check on %s.", rows, humanName(col))
	}
	return text + describeTrend(f)
}

func describeTrend(f Finding) string {
	if f.Previous == nil {
		return ""
	}
	switch {
	case f.Failing > *f.Previous:
		return fmt.Sprintf(" That is up from %s in the previous version.", formatCount(*f.Previous))
	case f.Failing < *f.Previous:
		return fmt.Sprintf(" That is down from %s in the previous version.", formatCount(*f.Previous))
	}
	return " The same as in the previous version."
}

func humanName(column string) string {
	return strings.ReplaceAll(strings.TrimSpace(column), "_", " ")
}

func formatCount(n int64) string {
	s := fmt.Sprintf("%d", n)
	if n < 0 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

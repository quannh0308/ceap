package check

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Bounds are a numeric column's smallest and largest value in the profile.
type Bounds struct {
	Min, Max float64
}

const (
	NearAllShare  = 0.999
	NearNoneShare = 0.0001
)

// Measure holds what the filter judges proposed checks by: each rule's match count, the row count, the column bounds and the findings.
type Measure struct {
	Matches  []int64
	Rows     int64
	Bounds   map[string]Bounds
	Findings []Finding
}

func FilterUseful(cands []Check, m Measure) (kept []Check, dropped []string) {
	for i := range cands {
		c := cands[i]
		n := int64(-1)
		if i < len(m.Matches) {
			n = m.Matches[i]
		}
		if reason := judgeUseful(c, n, m); reason != "" {
			dropped = append(dropped, reason)
			continue
		}
		c.Matches, c.Rows = &n, m.Rows
		kept = append(kept, c)
	}
	return kept, dropped
}

func SelectUseless(existing []Check, bounds map[string]Bounds, findings []Finding) []Check {
	var out []Check
	for i := range existing {
		c := existing[i]
		if c.Status != StatusProposed || c.Matches == nil {
			continue
		}
		m := Measure{Rows: c.Rows, Bounds: bounds, Findings: findings}
		if judgeUseful(c, *c.Matches, m) != "" {
			c.Status = StatusDropped
			out = append(out, c)
		}
	}
	return out
}

func judgeUseful(c Check, n int64, m Measure) string {
	switch {
	case n < 0:
		return fmt.Sprintf("%s: the rule did not run on the data", c.Rule)
	case n == 0 || n == m.Rows:
		return fmt.Sprintf("%s: matches %d of %d rows, so it tells nothing", c.Rule, n, m.Rows)
	case IsPlainRange(c.Rule, m.Bounds):
		return fmt.Sprintf("%s: restates the column's min and max", c.Rule)
	case isExtreme(n, m.Rows) && !ExplainsFinding(c, n, m.Findings):
		return fmt.Sprintf("%s: matches %d of %d rows, so it only restates the column", c.Rule, n, m.Rows)
	}
	return ""
}

func isExtreme(n, rows int64) bool {
	share := float64(n) / float64(rows)
	return share > NearAllShare || share < NearNoneShare
}

func ExplainsFinding(c Check, matches int64, findings []Finding) bool {
	if c.Kind != KindExpected {
		return false
	}
	cols := ReadColumns(c.Rule)
	return slices.ContainsFunc(findings, func(f Finding) bool {
		return f.Failing >= matches && slices.Contains(cols, f.Column)
	})
}

type bound struct {
	op    string
	value float64
}

func IsPlainRange(rule string, bounds map[string]Bounds) bool {
	column, limits, ok := readRange(rule)
	b, known := bounds[column]
	if !ok || !known {
		return false
	}
	return holds(limits, b.Min) && holds(limits, b.Max)
}

func readRange(rule string) (string, []bound, bool) {
	raw, err := splitTokens(rule)
	tokens := joinSigns(raw)
	if err != nil || len(tokens) < 3 {
		return "", nil, false
	}
	column := strings.Trim(tokens[0], `"`)
	var limits []bound
	for len(tokens) > 0 {
		next, rest, ok := readLimit(tokens, column)
		if !ok {
			return "", nil, false
		}
		limits, tokens = append(limits, next...), rest
		if len(tokens) > 0 && !strings.EqualFold(tokens[0], "and") {
			return "", nil, false
		}
		tokens = tokens[min(1, len(tokens)):]
	}
	return column, limits, true
}

func readLimit(tokens []string, column string) ([]bound, []string, bool) {
	if len(tokens) < 3 || strings.Trim(tokens[0], `"`) != column {
		return nil, nil, false
	}
	if strings.EqualFold(tokens[1], "between") && len(tokens) >= 5 && strings.EqualFold(tokens[3], "and") {
		lo, okLo := readNumber(tokens[2])
		hi, okHi := readNumber(tokens[4])
		return []bound{{">=", lo}, {"<=", hi}}, tokens[5:], okLo && okHi
	}
	v, ok := readNumber(tokens[2])
	if !ok || !slices.Contains([]string{"<", ">", "<=", ">="}, tokens[1]) {
		return nil, nil, false
	}
	return []bound{{tokens[1], v}}, tokens[3:], true
}

func joinSigns(in []string) []string {
	var out []string
	for i := 0; i < len(in); i++ {
		if in[i] == "-" && i+1 < len(in) && (len(out) == 0 || !isOperand(out[len(out)-1])) {
			out = append(out, "-"+in[i+1])
			i++
			continue
		}
		out = append(out, in[i])
	}
	return out
}

func isOperand(t string) bool {
	_, number := readNumber(t)
	lower := strings.ToLower(t)
	return t == ")" || number || (isWord(t) && lower != "and" && lower != "between")
}

func readNumber(t string) (float64, bool) {
	v, err := strconv.ParseFloat(t, 64)
	return v, err == nil
}

func holds(limits []bound, x float64) bool {
	for _, l := range limits {
		ok := map[string]bool{"<": x < l.value, ">": x > l.value, "<=": x <= l.value, ">=": x >= l.value}[l.op]
		if !ok {
			return false
		}
	}
	return true
}

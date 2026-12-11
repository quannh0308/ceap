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

func FilterUseful(cands []Check, matches []int64, rows int64, bounds map[string]Bounds) (kept []Check, dropped []string) {
	for i := range cands {
		c := cands[i]
		switch {
		case i >= len(matches) || matches[i] < 0:
			dropped = append(dropped, fmt.Sprintf("%s: the rule did not run on the data", c.Rule))
		case matches[i] == 0 || matches[i] == rows:
			dropped = append(dropped, fmt.Sprintf("%s: matches %d of %d rows, so it tells nothing", c.Rule, matches[i], rows))
		case IsPlainRange(c.Rule, bounds):
			dropped = append(dropped, fmt.Sprintf("%s: restates the column's min and max", c.Rule))
		default:
			n := matches[i]
			c.Matches, c.Rows = &n, rows
			kept = append(kept, c)
		}
	}
	return kept, dropped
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

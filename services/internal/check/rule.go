package check

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const MaxRuleLength = 500

var BuiltInKinds = []string{"not_empty", "unique_key", "non_negative", "pattern", "fresh", "volume"}

var LearnedKinds = []string{"anomaly"}

var ErrBadRule = errors.New("check rule is not allowed")

var (
	tokenPattern = regexp.MustCompile(`^\s*('(?:[^']|'')*'|"[^"]+"|[A-Za-z_][A-Za-z0-9_]*|[0-9]+(?:\.[0-9]+)?|<>|!=|<=|>=|\|\||[=<>+\-*/%(),])`)
	keywords     = []string{"and", "or", "not", "is", "null", "like", "in", "between", "true", "false", "case", "when", "then", "else", "end", "as", "varchar", "bigint", "double", "date", "timestamp"}
	functions    = []string{"regexp_like", "length", "lower", "upper", "trim", "coalesce", "abs", "substr", "cast", "round"}
	predicates   = []string{"=", "<>", "!=", "<", ">", "<=", ">=", "like", "is", "in", "between", "regexp_like", "true", "false", "not"}
)

func ValidateRule(rule string, columns []string) error {
	if rule == "" || len(rule) > MaxRuleLength {
		return fmt.Errorf("%w: must be 1-%d characters", ErrBadRule, MaxRuleLength)
	}
	tokens, err := splitTokens(rule)
	if err != nil {
		return err
	}
	depth, boolean := 0, false
	for i, t := range tokens {
		next := ""
		if i+1 < len(tokens) {
			next = tokens[i+1]
		}
		if err := checkToken(t, next, columns); err != nil {
			return err
		}
		depth += map[string]int{"(": 1, ")": -1}[t]
		if depth < 0 {
			return fmt.Errorf("%w: unbalanced parentheses", ErrBadRule)
		}
		boolean = boolean || slices.Contains(predicates, strings.ToLower(t))
	}
	if depth != 0 || !boolean {
		return fmt.Errorf("%w: must be a balanced true or false condition", ErrBadRule)
	}
	return nil
}

func splitTokens(rule string) ([]string, error) {
	var tokens []string
	rest := rule
	for strings.TrimSpace(rest) != "" {
		m := tokenPattern.FindStringSubmatch(rest)
		if m == nil {
			left := strings.TrimSpace(rest)
			return nil, fmt.Errorf("%w: cannot read %q", ErrBadRule, left[:min(10, len(left))])
		}
		tokens = append(tokens, m[1])
		rest = rest[len(m[0]):]
	}
	return tokens, nil
}

func checkToken(t, next string, columns []string) error {
	lower := strings.ToLower(t)
	switch {
	case strings.HasPrefix(t, "'"), !isWord(t):
		return nil
	case strings.HasPrefix(t, `"`):
		return requireColumn(strings.Trim(t, `"`), columns)
	case next == "(" && (slices.Contains(functions, lower) || slices.Contains(keywords, lower)):
		return nil
	case next == "(":
		return fmt.Errorf("%w: function %s is not on the allow list", ErrBadRule, t)
	case slices.Contains(keywords, lower):
		return nil
	}
	return requireColumn(t, columns)
}

func isWord(t string) bool {
	c := t[0]
	return c == '"' || c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func requireColumn(name string, columns []string) error {
	if slices.ContainsFunc(columns, func(c string) bool { return strings.EqualFold(c, name) }) {
		return nil
	}
	return fmt.Errorf("%w: %s is not a column of this dataset", ErrBadRule, name)
}

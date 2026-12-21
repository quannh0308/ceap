package main

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
)

// shortcut: the filter runs business rules of the form `<column> <op> <number>` joined by and, or, not and
// parentheses, on the unit's score columns; a rule with text values, in, like or between is refused until the filter
// runs its rules in SQL.
type ruleExpr func(values map[string]float64) bool

func parseRule(rule string) (ruleExpr, error) {
	p := &ruleParser{tokens: ruleTokens(rule)}
	e, err := p.or()
	if err != nil {
		return nil, err
	}
	if p.i != len(p.tokens) {
		return nil, fmt.Errorf("the rule %q has words after its end: %s", rule, p.tokens[p.i])
	}
	return e, nil
}

func ruleTokens(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		c := rune(s[i])
		switch {
		case unicode.IsSpace(c):
			i++
		case strings.ContainsRune("()", c):
			out, i = append(out, string(c)), i+1
		case strings.ContainsRune("<>=!", c):
			j := i + 1
			for j < len(s) && strings.ContainsRune("<>=", rune(s[j])) {
				j++
			}
			out, i = append(out, s[i:j]), j
		default:
			j := i
			for j < len(s) && !unicode.IsSpace(rune(s[j])) && !strings.ContainsRune("()<>=!", rune(s[j])) {
				j++
			}
			out, i = append(out, s[i:j]), j
		}
	}
	return out
}

type ruleParser struct {
	tokens []string
	i      int
}

func (p *ruleParser) peek() string {
	if p.i < len(p.tokens) {
		return strings.ToLower(p.tokens[p.i])
	}
	return ""
}

func (p *ruleParser) or() (ruleExpr, error) {
	left, err := p.and()
	for err == nil && p.peek() == "or" {
		p.i++
		var right ruleExpr
		if right, err = p.and(); err == nil {
			l := left
			left = func(v map[string]float64) bool { return l(v) || right(v) }
		}
	}
	return left, err
}

func (p *ruleParser) and() (ruleExpr, error) {
	left, err := p.not()
	for err == nil && p.peek() == "and" {
		p.i++
		var right ruleExpr
		if right, err = p.not(); err == nil {
			l := left
			left = func(v map[string]float64) bool { return l(v) && right(v) }
		}
	}
	return left, err
}

func (p *ruleParser) not() (ruleExpr, error) {
	if p.peek() == "not" {
		p.i++
		e, err := p.not()
		if err != nil {
			return nil, err
		}
		return func(v map[string]float64) bool { return !e(v) }, nil
	}
	if p.peek() == "(" {
		p.i++
		e, err := p.or()
		if err != nil {
			return nil, err
		}
		if p.peek() != ")" {
			return nil, fmt.Errorf("a parenthesis is not closed")
		}
		p.i++
		return e, nil
	}
	return p.compare()
}

var compares = map[string]func(a, b float64) bool{
	"=": func(a, b float64) bool { return a == b }, "<>": func(a, b float64) bool { return a != b }, "!=": func(a, b float64) bool { return a != b },
	"<": func(a, b float64) bool { return a < b }, ">": func(a, b float64) bool { return a > b },
	"<=": func(a, b float64) bool { return a <= b }, ">=": func(a, b float64) bool { return a >= b },
}

func (p *ruleParser) compare() (ruleExpr, error) {
	if p.i+3 > len(p.tokens) {
		return nil, fmt.Errorf("a rule part needs a column, a comparison and a number")
	}
	col, op, num := strings.Trim(p.tokens[p.i], `"`), p.tokens[p.i+1], p.tokens[p.i+2]
	f, ok := compares[op]
	n, err := strconv.ParseFloat(num, 64)
	if !ok || err != nil {
		return nil, fmt.Errorf("the filter runs rules like `rides >= 50`; %q %q %q is not one", col, op, num)
	}
	p.i += 3
	return func(v map[string]float64) bool {
		x, ok := v[col]
		return ok && f(x, n)
	}, nil
}

package check

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const (
	SourceProposed = "proposed"
	SourceFinding  = "finding"
	MaxProposed    = 10
	MaxExplain     = 400

	KindExpected = "expected"

	RemainderSuffix = ":other"
	KindRule        = "rule"

	StatusProposed = "proposed"
	StatusAccepted = "accepted"
	StatusRejected = "rejected"
	StatusDropped  = "dropped"
)

var (
	ErrBadCheck      = errors.New("check is not valid")
	ErrCheckNotFound = errors.New("check not found")
)

// Check is a proposed or accepted rule on one dataset, kept across versions.
type Check struct {
	ID      string
	Kind    string
	Column  string
	Rule    string
	Explain string
	Source  string
	Status  string
	Covers  string
	Matches *int64
	Rows    int64
}

type Store interface {
	ListChecks(ctx context.Context, datasetID string) ([]Check, error)
	PutCheck(ctx context.Context, datasetID string, c Check) error
}

type Proposal struct {
	Kind, Column, Rule, Explain string
}

func ProposedCheckID(rule string) string {
	sum := sha256.Sum256([]byte(strings.Join(strings.Fields(strings.ToLower(rule)), " ")))
	return "proposed:" + hex.EncodeToString(sum[:])[:10]
}

func ValidateProposals(in []Proposal, columns []string) (kept []Check, dropped []string) {
	for _, p := range in {
		c, err := buildProposed(p, columns)
		if err != nil {
			dropped = append(dropped, err.Error())
			continue
		}
		if len(kept) < MaxProposed && !slices.ContainsFunc(kept, func(k Check) bool { return k.ID == c.ID }) {
			kept = append(kept, c)
		}
	}
	return kept, dropped
}

func buildProposed(p Proposal, columns []string) (Check, error) {
	if p.Kind != KindExpected && p.Kind != KindRule {
		return Check{}, fmt.Errorf("%w: kind %q", ErrBadCheck, p.Kind)
	}
	if !slices.Contains(columns, p.Column) {
		return Check{}, fmt.Errorf("%w: %s is not a column", ErrBadCheck, p.Column)
	}
	rule := strings.TrimSpace(p.Rule)
	if err := ValidateRule(rule, columns); err != nil {
		return Check{}, err
	}
	explain := strings.TrimSpace(p.Explain)
	if explain == "" {
		return Check{}, fmt.Errorf("%w: no explanation", ErrBadCheck)
	}
	return Check{ID: ProposedCheckID(rule), Kind: p.Kind, Column: p.Column, Rule: rule,
		Explain: explain[:min(len(explain), MaxExplain)], Source: SourceProposed, Status: StatusProposed}, nil
}

// Edit is a person's change to a proposed check; an empty field keeps the old value, except the rule.
type Edit struct {
	Rule, Explain, Kind string
}

func ReviewCheck(c Check, action string, e Edit, columns []string) (Check, error) {
	switch action {
	case "accept":
		c.Status = StatusAccepted
	case "reject":
		c.Status = StatusRejected
	case "edit":
		return editCheck(c, e, columns)
	default:
		return Check{}, fmt.Errorf("%w: action %q", ErrBadCheck, action)
	}
	return c, nil
}

func editCheck(c Check, e Edit, columns []string) (Check, error) {
	rule := strings.TrimSpace(e.Rule)
	if err := ValidateRule(rule, columns); err != nil {
		return Check{}, err
	}
	switch e.Kind {
	case "":
	case KindRule, KindExpected:
		c.Kind = e.Kind
	default:
		return Check{}, fmt.Errorf("%w: kind %q", ErrBadCheck, e.Kind)
	}
	if explain := strings.TrimSpace(e.Explain); explain != "" {
		c.Explain = explain[:min(len(explain), MaxExplain)]
	}
	c.Rule, c.Status, c.Matches = rule, StatusAccepted, nil
	return c, nil
}

func MarkExpected(f Finding, explain string) Check {
	return Check{ID: "expected:" + f.CheckID, Kind: KindExpected, Column: f.Column, Covers: f.CheckID,
		Explain: explain, Source: SourceFinding, Status: StatusAccepted}
}

func MergeProposed(existing, fresh []Check) []Check {
	var out []Check
	for i := range fresh {
		if !slices.ContainsFunc(existing, func(e Check) bool { return e.ID == fresh[i].ID }) {
			out = append(out, fresh[i])
		}
	}
	return out
}

func IsRunnable(c Check, columns []string) bool {
	return c.Status == StatusAccepted && c.Rule != "" && ValidateRule(c.Rule, columns) == nil
}

func CollectExpected(checks []Check) map[string]string {
	out := map[string]string{}
	for i := range checks {
		c := &checks[i]
		if c.Status != StatusAccepted || c.Kind != KindExpected {
			continue
		}
		if c.Covers != "" {
			out[c.Covers] = c.Explain
			continue
		}
		for _, col := range ReadColumns(c.Rule) {
			out["column:"+col] = c.Explain
		}
	}
	return out
}

func ReadColumns(rule string) []string {
	tokens, err := splitTokens(rule)
	if err != nil {
		return nil
	}
	var out []string
	for i, t := range tokens {
		next := ""
		if i+1 < len(tokens) {
			next = tokens[i+1]
		}
		lower := strings.ToLower(t)
		if strings.HasPrefix(t, "'") || !isWord(t) || next == "(" || slices.Contains(keywords, lower) {
			continue
		}
		if name := strings.Trim(t, `"`); !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func HasExpectedColumns(expected map[string]string) bool {
	for k := range expected {
		if strings.HasPrefix(k, "column:") {
			return true
		}
	}
	return false
}

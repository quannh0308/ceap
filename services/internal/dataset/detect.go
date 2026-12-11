package dataset

import (
	"cmp"
	"slices"
	"strings"
)

const (
	maxNullShare     = 0.01
	minDistinctRatio = 0.001
)

var keyNameParts = []string{"id", "code", "key", "number", "no"}

type Candidate struct {
	Column        string
	Type          string
	DistinctRatio float64
	Named         bool
	PII           bool
}

func DetectKeyCandidates(cols []ColumnProfile, pii []string) []Candidate {
	var out []Candidate
	for n := range cols {
		c := &cols[n]
		if c.Type != "string" && c.Type != "bigint" {
			continue
		}
		if measureNullShare(*c) > maxNullShare || measureDistinctRatio(*c) < minDistinctRatio {
			continue
		}
		out = append(out, Candidate{
			Column: c.Name, Type: c.Type, DistinctRatio: measureDistinctRatio(*c),
			Named: hasNamePart(c.Name, keyNameParts), PII: slices.Contains(pii, c.Name),
		})
	}
	slices.SortStableFunc(out, compareKeyCandidates)
	return out
}

func compareKeyCandidates(a, b Candidate) int {
	if a.Named != b.Named {
		return compareFlag(b.Named, a.Named)
	}
	if a.PII != b.PII {
		return compareFlag(a.PII, b.PII)
	}
	return cmp.Compare(b.DistinctRatio, a.DistinctRatio)
}

func compareFlag(a, b bool) int {
	if a == b {
		return 0
	}
	if a {
		return 1
	}
	return -1
}

func DetectTimeCandidates(cols []ColumnProfile) []Candidate {
	var out []Candidate
	for n := range cols {
		c := &cols[n]
		if c.Type != "timestamp" && c.Type != "date" {
			continue
		}
		if measureNullShare(*c) > maxNullShare {
			continue
		}
		out = append(out, Candidate{Column: c.Name, Type: c.Type, DistinctRatio: measureDistinctRatio(*c)})
	}
	return out
}

func SuggestKeyPair(cols []ColumnProfile) []string {
	sorted := slices.Clone(cols)
	slices.SortStableFunc(sorted, func(a, b ColumnProfile) int {
		return cmp.Compare(measureDistinctRatio(b), measureDistinctRatio(a))
	})
	var pair []string
	top := sorted[:min(2, len(sorted))]
	for n := range top {
		c := &top[n]
		pair = append(pair, c.Name)
	}
	return pair
}

func measureNullShare(c ColumnProfile) float64 {
	if c.RowCount == 0 {
		return 0
	}
	return float64(c.NullCount) / float64(c.RowCount)
}

func measureDistinctRatio(c ColumnProfile) float64 {
	if c.RowCount == 0 {
		return 0
	}
	return float64(c.DistinctCount) / float64(c.RowCount)
}

func hasNamePart(name string, parts []string) bool {
	for part := range strings.SplitSeq(strings.ToLower(name), "_") {
		if slices.Contains(parts, part) {
			return true
		}
	}
	return false
}

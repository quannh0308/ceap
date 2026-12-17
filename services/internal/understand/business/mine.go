package business

import (
	"strings"
	"time"

	"cmp"
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const MaxQuestions = 8

// ScanLimitMessage is how Athena says a query passed the workgroup's bytes scanned limit.
const ScanLimitMessage = "Bytes scanned limit was exceeded"

type Result struct {
	Questions    []Fact
	Reads        []Read
	Probes       int
	WordingError string
	Roles        []RoleTag
	Links        []FoundLink
	Packs        []string    `json:",omitempty"`
	LeftOut      []string    `json:",omitempty"`
	StartedAt    time.Time   `json:",omitzero"`
	Collected    []Collected `json:",omitempty"`
	// TooLarge counts the probes the stage's per-query scan limit stopped; the other facts still count.
	TooLarge int `json:",omitempty"`
}

type Read struct {
	Dataset string
	Version int
}

func Probes(g Group) []Probe {
	return slices.Concat(OrderProbes(g), RepeatProbes(g), LagProbes(g), RateProbes(g), RFMProbes(g), TargetProbes(g))
}

func Mine(ctx context.Context, q readout.QueryRunner, g Group) (Result, error) {
	var facts []Fact
	for _, t := range g.Tables {
		facts = append(facts, MineProfiles(t)...)
	}
	probes := Probes(g)
	rows := make([][]readout.Row, len(probes))
	errs := make([]error, len(probes))
	var wg sync.WaitGroup
	for n, p := range probes {
		wg.Go(func() { rows[n], errs[n] = q.RunQuery(ctx, p.SQL, nil) })
	}
	wg.Wait()
	skipped := 0
	for n, p := range probes {
		switch {
		case errs[n] != nil && strings.Contains(errs[n].Error(), ScanLimitMessage):
			skipped++
		case errs[n] != nil:
			return Result{}, fmt.Errorf("mine facts: %w", errs[n])
		default:
			facts = append(facts, p.Facts(toCells(rows[n]))...)
		}
	}
	if len(facts) < MinFacts {
		facts = append(facts, PatternFacts(g)...)
	}
	ApplyWords(g, facts)
	return Result{Questions: PickQuestions(facts, FlagColumns(g)...), Reads: g.reads(), Probes: len(probes), Packs: packIDs(g.Packs), TooLarge: skipped}, nil
}

func packIDs(active []packs.Pack) []string {
	out := make([]string, 0, len(active))
	for ip := range active {
		out = append(out, active[ip].ID())
	}
	return out
}

func toCells(rows []readout.Row) [][]string {
	out := make([][]string, len(rows))
	for i, r := range rows {
		out[i] = r
	}
	return out
}

func sortFacts(f []Fact, flags []string) {
	top := 0.0
	for i := range f {
		if f[i].Kind == "concentration" {
			top = max(top, f[i].Score)
		}
	}
	rank := func(x Fact) (float64, int) {
		if !readsAny(x, flags) {
			return x.Score, 0
		}
		return max(x.Score, top), 1
	}
	slices.SortStableFunc(f, func(a, b Fact) int {
		sa, fa := rank(a)
		sb, fb := rank(b)
		return cmp.Or(cmp.Compare(sb, sa), cmp.Compare(fb, fa), cmp.Compare(b.Support, a.Support))
	})
}

func readsAny(f Fact, columns []string) bool {
	return slices.ContainsFunc(f.Columns, func(c string) bool { return slices.Contains(columns, c) })
}

func (g Group) reads() []Read {
	out := make([]Read, len(g.Tables))
	for i, t := range g.Tables {
		out[i] = Read{Dataset: t.Dataset, Version: t.Version}
	}
	return out
}

const MaxPerKind = 2

func PickQuestions(facts []Fact, flags ...string) []Fact {
	sortFacts(facts, flags)
	kinds := map[string]int{}
	var out, rest []Fact
	for i := range facts {
		f := facts[i]
		if kinds[f.Kind] < MaxPerKind {
			kinds[f.Kind]++
			out = append(out, f)
		} else {
			rest = append(rest, f)
		}
	}
	out = append(out, rest...)
	out = out[:min(MaxQuestions, len(out))]
	for i := range out {
		out[i].Next = PlanNext(&out[i])
	}
	return out
}

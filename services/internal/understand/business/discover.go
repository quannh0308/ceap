package business

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	MaxTables     = 6
	MinOverlap    = 0.5
	LinkProgram   = "program"
	LinkConfirmed = "confirmed"
	LinkFound     = "found"
)

type Candidate struct {
	Table  Table
	Column string
	Child  string
}

func isTestData(id string) bool {
	return strings.HasPrefix(id, "smoke_") || strings.HasPrefix(id, "smoke-")
}

func columnsOf(d dataset.Dataset) []string {
	cols := make([]string, 0, len(d.Schema.Meanings))
	for c := range d.Schema.Meanings {
		cols = append(cols, c)
	}
	slices.Sort(cols)
	return cols
}

func (g Group) has(id string) bool { return g.Table(id).Dataset != "" }

func FindCandidates(g Group, all []dataset.Dataset) []Candidate {
	var out []Candidate
	for id := range all {
		d := &all[id]
		if g.has(d.ID) || isTestData(d.ID) || d.Status != dataset.StatusReady || d.Schema.Status != dataset.SchemaConfirmed {
			continue
		}
		if c, ok := matchKey(g, *d); ok {
			out = append(out, c)
		}
	}
	return out
}

func matchKey(g Group, d dataset.Dataset) (Candidate, bool) {
	t := Table{Dataset: d.ID, Version: d.Version, Key: d.Schema.EntityKey}
	cols := columnsOf(d)
	for _, gt := range g.Tables {
		if len(t.Key) == 1 {
			if _, ok := gt.Column(t.Key[0]); ok {
				return Candidate{Table: t, Column: t.Key[0], Child: gt.Dataset}, true
			}
		}
		if len(gt.Key) == 1 && slices.Contains(cols, gt.Key[0]) {
			return Candidate{Table: t, Column: gt.Key[0], Child: d.ID}, true
		}
	}
	return Candidate{}, false
}

func OverlapSQL(g Group, c Candidate) string {
	child, parent := g.Table(c.Child), c.Table
	if c.Child == c.Table.Dataset {
		child, parent = c.Table, g.Table(otherHolder(g, c.Column))
	}
	k := Quote(c.Column)
	return fmt.Sprintf(`SELECT count(*), count_if(p.k IS NOT NULL) FROM (SELECT DISTINCT CAST(%s AS varchar) k FROM %s a) c LEFT JOIN (SELECT DISTINCT CAST(%s AS varchar) k FROM %s b) p ON p.k = c.k`,
		k, Pin(child), k, Pin(parent))
}

func otherHolder(g Group, col string) string {
	for _, t := range g.Tables {
		if len(t.Key) == 1 && t.Key[0] == col {
			return t.Dataset
		}
	}
	return g.Main
}

// FoundLink is a table linked to the group by a shared key column.
type FoundLink struct {
	Dataset   string
	Column    string
	Overlap   float64
	NameMatch float64
	Source    string
}

func NameMatch(a, b string) float64 {
	ta, tb := strings.Split(a, "_"), strings.Split(b, "_")
	shared := 0
	for _, w := range ta {
		if slices.Contains(tb, w) {
			shared++
		}
	}
	return math.Round(100*float64(shared)/float64(max(len(ta)+len(tb)-shared, 1))) / 100
}

func Discover(ctx context.Context, q readout.QueryRunner, s Sources, g Group, all []dataset.Dataset) (Group, error) {
	for len(g.Tables) < MaxTables {
		cands, err := admittedCandidates(ctx, s, FindCandidates(g, all))
		if err != nil {
			return Group{}, err
		}
		ids, found := linkedCandidates(ctx, q, g, cands)
		g.Found = append(g.Found, found...)
		if len(ids) == 0 {
			break
		}
		tables, err := loadTables(ctx, s, ids[:min(len(ids), MaxTables-len(g.Tables))])
		if err != nil {
			return Group{}, err
		}
		g.Tables = append(g.Tables, tables...)
	}
	g.Links = FindLinks(g.Tables)
	return g, nil
}

func admittedCandidates(ctx context.Context, s Sources, cands []Candidate) ([]Candidate, error) {
	out := cands[:0:0]
	for i := range cands {
		ok, err := s.Admits(ctx, cands[i].Table.Dataset, cands[i].Column)
		if err != nil {
			return nil, fmt.Errorf("link candidate %s: %w", cands[i].Table.Dataset, err)
		}
		if ok {
			out = append(out, cands[i])
		}
	}
	return out, nil
}

func linkedCandidates(ctx context.Context, q readout.QueryRunner, g Group, cands []Candidate) ([]string, []FoundLink) {
	share := make([]float64, len(cands))
	var wg sync.WaitGroup
	for n := range cands {
		wg.Go(func() {
			rows, err := q.RunQuery(ctx, OverlapSQL(g, cands[n]), nil)
			if err == nil {
				share[n] = overlapShare(rows)
			}
		})
	}
	wg.Wait()
	var ids []string
	var found []FoundLink
	for n := range cands {
		c := &cands[n]
		if share[n] < MinOverlap {
			continue
		}
		ids = append(ids, c.Table.Dataset)
		found = append(found, FoundLink{Dataset: c.Table.Dataset, Column: c.Column, Overlap: math.Round(share[n]*1000) / 1000,
			NameMatch: NameMatch(c.Table.Dataset, g.Main), Source: LinkFound})
	}
	return ids, found
}

func loadTables(ctx context.Context, s Sources, ids []string) ([]Table, error) {
	out := make([]Table, len(ids))
	errs := make([]error, len(ids))
	var wg sync.WaitGroup
	for n, id := range ids {
		wg.Go(func() { out[n], errs[n] = LoadTable(ctx, s, id) })
	}
	wg.Wait()
	return out, errors.Join(errs...)
}

func overlapShare(rows []readout.Row) float64 {
	if len(rows) != 1 {
		return 0
	}
	v, err := parseInts(rows[0], 2)
	if err != nil || v[0] == 0 {
		return 0
	}
	return float64(v[1]) / float64(v[0])
}

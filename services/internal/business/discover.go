package business

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/readout"
)

const (
	MaxTables  = 6
	MinOverlap = 0.5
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
	k := quote(c.Column)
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

func Discover(ctx context.Context, q readout.QueryRunner, s Sources, g Group, all []dataset.Dataset) (Group, error) {
	for len(g.Tables) < MaxTables {
		ids := linkedCandidates(ctx, q, g, FindCandidates(g, all))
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

func linkedCandidates(ctx context.Context, q readout.QueryRunner, g Group, cands []Candidate) []string {
	ok := make([]bool, len(cands))
	var wg sync.WaitGroup
	for n := range cands {
		wg.Go(func() {
			rows, err := q.RunQuery(ctx, OverlapSQL(g, cands[n]), nil)
			ok[n] = err == nil && overlaps(rows)
		})
	}
	wg.Wait()
	var ids []string
	for n := range cands {
		if ok[n] {
			ids = append(ids, cands[n].Table.Dataset)
		}
	}
	return ids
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

func overlaps(rows []readout.Row) bool {
	if len(rows) != 1 {
		return false
	}
	v, err := parseInts(rows[0], 2)
	return err == nil && v[0] > 0 && float64(v[1]) >= MinOverlap*float64(v[0])
}

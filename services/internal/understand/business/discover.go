package business

import (
	"cmp"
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
	MaxTables  = 20
	MinOverlap = 0.5
	// HashFilterRows is the side size above which both sides of a probe keep only keys with the same hash bucket.
	HashFilterRows = 10_000_000
	// ProbeKeyBytes is the scan estimate of one key value; Athena reads only the key column.
	ProbeKeyBytes = 16
	// AthenaMinBytes is the least Athena bills for one query, and AthenaUSDPerTB its price.
	AthenaMinBytes = 10_000_000
	AthenaUSDPerTB = 5.0
	LinkProgram    = "program"
	LinkConfirmed  = "confirmed"
	LinkFound      = "found"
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
	where := ""
	if max(child.Rows, parent.Rows) > HashFilterRows {
		where = fmt.Sprintf(" WHERE abs(from_big_endian_64(xxhash64(to_utf8(CAST(%s AS varchar))))) %% 100 = 0", k)
	}
	return fmt.Sprintf(`SELECT count(*), count_if(p.k IS NOT NULL) FROM (SELECT DISTINCT CAST(%s AS varchar) k FROM %s a%s) c LEFT JOIN (SELECT DISTINCT CAST(%s AS varchar) k FROM %s b%s) p ON p.k = c.k`,
		k, Pin(child), where, k, Pin(parent), where)
}

// ProbeUSD is the Athena estimate of one probe: the two key columns, at least the billed minimum.
func ProbeUSD(g Group, c Candidate) float64 {
	child, parent := g.Table(c.Child), c.Table
	if c.Child == c.Table.Dataset {
		child, parent = c.Table, g.Table(otherHolder(g, c.Column))
	}
	bytes := max(float64((child.Rows+parent.Rows)*ProbeKeyBytes), AthenaMinBytes)
	return bytes / 1e12 * AthenaUSDPerTB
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

// ProbeGate reserves the overlap probes of one discovery round as one cost, and settles it after.
type ProbeGate interface {
	ReserveProbes(ctx context.Context, usd float64) (string, error)
	SettleProbes(ctx context.Context, id string, usd float64) error
}

func Discover(ctx context.Context, q readout.QueryRunner, s Sources, g Group, all []dataset.Dataset) (Group, error) {
	for len(g.Tables) < MaxTables {
		cands, err := admittedCandidates(ctx, s, FindCandidates(g, all))
		if err != nil || len(cands) == 0 {
			return finishDiscovery(g), err
		}
		for i := range cands {
			cands[i].Table.Rows = rowsOf(all, cands[i].Table.Dataset)
		}
		ids, found, err := probeRound(ctx, q, s.Probes, g, cands)
		if err != nil {
			return Group{}, err
		}
		g.Found = append(g.Found, found...)
		if len(ids) == 0 {
			break
		}
		room := MaxTables - len(g.Tables)
		g.LeftOut = append(g.LeftOut, ids[min(len(ids), room):]...)
		tables, err := loadTables(ctx, s, ids[:min(len(ids), room)])
		if err != nil {
			return Group{}, err
		}
		g.Tables = append(g.Tables, tables...)
	}
	return finishDiscovery(g), nil
}

func finishDiscovery(g Group) Group {
	g.Links = FindLinks(g.Tables)
	return g
}

func rowsOf(all []dataset.Dataset, id string) int64 {
	for i := range all {
		if all[i].ID == id {
			return all[i].RowCount
		}
	}
	return 0
}

func probeRound(ctx context.Context, q readout.QueryRunner, gate ProbeGate, g Group, cands []Candidate) ([]string, []FoundLink, error) {
	usd := 0.0
	for i := range cands {
		usd += ProbeUSD(g, cands[i])
	}
	if gate == nil {
		ids, found := linkedCandidates(ctx, q, g, cands)
		return ids, found, nil
	}
	id, err := gate.ReserveProbes(ctx, usd)
	if err != nil {
		return nil, nil, fmt.Errorf("reserve the link probes of %s: %w", g.Main, err)
	}
	ids, found := linkedCandidates(ctx, q, g, cands)
	return ids, found, gate.SettleProbes(ctx, id, usd)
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
	order := make([]int, 0, len(cands))
	for n := range cands {
		if share[n] >= MinOverlap {
			order = append(order, n)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(share[b], share[a]) })
	var ids []string
	var found []FoundLink
	for _, n := range order {
		c := &cands[n]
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

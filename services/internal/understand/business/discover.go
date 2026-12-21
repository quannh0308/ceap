package business

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	MaxTables  = 20
	MinOverlap = 0.5
	// HashFilterKeys is the distinct key count above which both sides of a probe keep only keys of the same hash
	// bucket, 1 in 100; below it the sample of keys would be too small to judge the overlap.
	HashFilterKeys = 10_000_000
	// ProbeKeyBytes is the scan estimate of one key value; Athena reads only the key column.
	ProbeKeyBytes = 16
	// AthenaMinBytes is the least Athena bills for one query, and AthenaUSDPerTB its price.
	AthenaMinBytes = 10_000_000
	AthenaUSDPerTB = prices.AthenaTB
	LinkProgram    = "program"
	LinkConfirmed  = "confirmed"
	LinkFound      = "found"
)

type Candidate struct {
	Table  Table
	Column string
	Child  string
	// Parent and ParentColumn name the other side of a fk_<table>_<column> link, whose two columns differ.
	Parent, ParentColumn string
}

var fkName = regexp.MustCompile(`^fk_([a-z0-9]+)_([a-z0-9_]+)$`)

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
	t := Table{Dataset: d.ID, Version: d.Version, Key: OwnKey(d.ID, d.Schema.EntityKey)}
	cols := columnsOf(d)
	if c, ok := matchForeignKey(g, t, cols); ok {
		return c, true
	}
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

// matchForeignKey links a table through a column named fk_<table>_<column>, in either direction; the parent side
// is that column, else pk, else the parent's one key column.
func matchForeignKey(g Group, t Table, cols []string) (Candidate, bool) {
	for _, gt := range g.Tables {
		if c, ok := referredBy(gt, t, cols); ok {
			return c, true
		}
		if c, ok := refersToGroup(gt, t, cols); ok {
			return c, true
		}
	}
	return Candidate{}, false
}

// referredBy is a group table whose fk column points at the candidate.
func referredBy(gt, t Table, cols []string) (Candidate, bool) {
	has := func(n string) bool { return slices.Contains(cols, n) }
	for i := range gt.Columns {
		want, ok := refersTo(gt.Columns[i].Name, t.Dataset)
		if p := parentColumn(want, has, t.Key); ok && p != "" {
			return Candidate{Table: t, Column: gt.Columns[i].Name, Child: gt.Dataset, Parent: t.Dataset, ParentColumn: p}, true
		}
	}
	return Candidate{}, false
}

// refersToGroup is a candidate fk column that points at a group table.
func refersToGroup(gt, t Table, cols []string) (Candidate, bool) {
	has := func(n string) bool { _, ok := gt.Column(n); return ok }
	for _, c := range cols {
		want, ok := refersTo(c, gt.Dataset)
		if p := parentColumn(want, has, gt.Key); ok && p != "" {
			return Candidate{Table: t, Column: c, Child: t.Dataset, Parent: gt.Dataset, ParentColumn: p}, true
		}
	}
	return Candidate{}, false
}

func refersTo(col, id string) (string, bool) {
	m := fkName.FindStringSubmatch(col)
	if len(m) < 3 || (id != m[1] && !strings.HasSuffix(id, "_"+m[1])) {
		return "", false
	}
	return m[2], true
}

func parentColumn(want string, has func(string) bool, key []string) string {
	switch {
	case has(want):
		return want
	case has("pk"):
		return "pk"
	case len(key) == 1:
		return key[0]
	}
	return ""
}

// sides are the child and parent tables of a probe and the column each side reads.
func sides(g Group, c Candidate) (child, parent Table, childCol, parentCol string) {
	child, parent = g.Table(c.Child), c.Table
	switch {
	case c.Parent != "" && c.Child == c.Table.Dataset:
		child, parent = c.Table, g.Table(c.Parent)
	case c.Child == c.Table.Dataset:
		child, parent = c.Table, g.Table(otherHolder(g, c.Column))
	}
	return child, parent, c.Column, cmp.Or(c.ParentColumn, c.Column)
}

func OverlapSQL(g Group, c Candidate) string {
	child, parent, childCol, parentCol := sides(g, c)
	big := max(keysOf(child, childCol), keysOf(parent, parentCol)) > HashFilterKeys
	return fmt.Sprintf(`SELECT count(*), count_if(p.k IS NOT NULL) FROM (%s) c LEFT JOIN (%s) p ON p.k = c.k`,
		distinctKeys(child, childCol, big), distinctKeys(parent, parentCol, big))
}

func distinctKeys(t Table, col string, hashed bool) string {
	k := Quote(col)
	where := ""
	if hashed {
		where = fmt.Sprintf(" WHERE abs(from_big_endian_64(xxhash64(to_utf8(CAST(%s AS varchar))))) %% 100 = 0", k)
	}
	return fmt.Sprintf("SELECT DISTINCT CAST(%s AS varchar) k FROM %s a%s", k, Pin(t), where)
}

// ProbeUSD is the Athena estimate of one probe: the two key columns, at least the billed minimum.
func ProbeUSD(g Group, c Candidate) float64 {
	child, parent, _, _ := sides(g, c)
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
		if err := profileCandidates(ctx, s, cands); err != nil {
			return Group{}, err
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

// profileCandidates reads each candidate's profile, so a probe knows how many distinct keys each side holds.
func profileCandidates(ctx context.Context, s Sources, cands []Candidate) error {
	ids := make([]string, len(cands))
	for i := range cands {
		ids[i] = cands[i].Table.Dataset
	}
	tables, err := loadTables(ctx, s, ids)
	if err != nil {
		return err
	}
	for i := range cands {
		cands[i].Table = tables[i]
	}
	return nil
}

// keysOf is how many distinct values a probe column holds, from its profile, else the table's rows.
func keysOf(t Table, col string) int64 {
	if c, ok := t.Column(col); ok && c.DistinctCount > 0 {
		return c.DistinctCount
	}
	return t.Rows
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

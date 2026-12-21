// Package business mines notable facts from a dataset and the datasets
// linked to it, and turns the strongest facts into questions.
package business

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

var ErrNoReadyVersion = fmt.Errorf("no ready, confirmed version: %w", program.ErrSchemaNotConfirmed)

type Table struct {
	Dataset string
	Version int
	Rows    int64
	Key     []string
	Time    string
	Columns []dataset.ColumnProfile
	Notes   *Notes
}

type Notes struct {
	About    string
	Meaning  map[string]string
	PII      []string
	Personal map[string]string
	RowNoun  string
}

type Link struct {
	From, To string
	Column   string
}

type Group struct {
	Main    string
	Tables  []Table
	Links   []Link
	Model   *Model
	Found   []FoundLink
	Packs   []packs.Pack
	LeftOut []string
}

type Versions interface {
	ListDatasetVersions(ctx context.Context, id string) ([]dataset.Dataset, error)
}

type Sources struct {
	Versions  Versions
	Profiles  dataset.ProfileReader
	Programs  []program.Version
	Worder    QuestionWorder
	Models    Champions
	Roles     RoleReader
	Confirmed []string
	Packs     []packs.Pack
	Admit     Admit
	Probes    ProbeGate
}

// Admit says whether a family may take a dataset joined on a column; an empty column is a join named by a program,
// a confirmed link or a stored mining result. A nil Admit takes every dataset.
type Admit func(ctx context.Context, id, column string) (bool, error)

// Admits applies the filter; the family's own main table is always taken.
func (s Sources) Admits(ctx context.Context, id, column string) (bool, error) {
	if s.Admit == nil {
		return true, nil
	}
	return s.Admit(ctx, id, column)
}

type RoleReader interface {
	TagRoles(ctx context.Context, g Group) ([]RoleTag, error)
}

func GroupJoins(id string, programs []program.Version) []string {
	var out []string
	for ip := range programs {
		p := &programs[ip]
		if p.DatasetID != id {
			continue
		}
		for _, joined := range program.ReadJoins(p.SpecYAML) {
			if joined != id && !slices.Contains(out, joined) {
				out = append(out, joined)
			}
		}
	}
	slices.Sort(out)
	return out
}

func PickReady(all []dataset.Dataset) (dataset.Dataset, bool) {
	for id := range all {
		d := &all[id]
		if d.Status == dataset.StatusReady && d.Schema.Status == dataset.SchemaConfirmed {
			return *d, true
		}
	}
	return dataset.Dataset{}, false
}

// LoadVersion loads one version of a table, ready or not, with its profile.
func LoadVersion(ctx context.Context, s Sources, id string, version int) (Table, error) {
	all, err := s.Versions.ListDatasetVersions(ctx, id)
	if err != nil {
		return Table{}, fmt.Errorf("load table %s: %w", id, err)
	}
	i := slices.IndexFunc(all, func(d dataset.Dataset) bool { return d.Version == version })
	if i < 0 {
		return Table{}, fmt.Errorf("load table %s version %d: %w", id, version, ErrNoReadyVersion)
	}
	d := all[i]
	cols, err := s.Profiles.ReadProfile(ctx, id, d.Version)
	if err != nil {
		return Table{}, fmt.Errorf("load table %s: %w", id, err)
	}
	return Table{Dataset: id, Version: d.Version, Rows: d.RowCount, Key: OwnKey(id, d.Schema.EntityKey), Time: d.Schema.TimeColumn,
		Columns: cols, Notes: &Notes{About: d.Schema.Summary, Meaning: d.Schema.Meanings, PII: d.Schema.PIIColumns, Personal: personalKinds(d.Schema), RowNoun: d.Schema.RowNoun}}, nil
}

func LoadTable(ctx context.Context, s Sources, id string) (Table, error) {
	all, err := s.Versions.ListDatasetVersions(ctx, id)
	if err != nil {
		return Table{}, fmt.Errorf("load table %s: %w", id, err)
	}
	d, ok := PickReady(all)
	if !ok {
		return Table{}, fmt.Errorf("load table %s: %w", id, ErrNoReadyVersion)
	}
	cols, err := s.Profiles.ReadProfile(ctx, id, d.Version)
	if err != nil {
		return Table{}, fmt.Errorf("load table %s: %w", id, err)
	}
	return Table{Dataset: id, Version: d.Version, Rows: d.RowCount, Key: OwnKey(id, d.Schema.EntityKey), Time: d.Schema.TimeColumn,
		Columns: cols, Notes: &Notes{About: d.Schema.Summary, Meaning: d.Schema.Meanings, PII: d.Schema.PIIColumns, Personal: personalKinds(d.Schema), RowNoun: d.Schema.RowNoun}}, nil
}

func LoadGroup(ctx context.Context, s Sources, id string) (Group, error) {
	main, err := LoadTable(ctx, s, id)
	if err != nil {
		return Group{}, err
	}
	ids, found, err := admittedJoins(ctx, s, id)
	if err != nil {
		return Group{}, err
	}
	joined, err := loadTables(ctx, s, ids)
	if err != nil {
		return Group{}, err
	}
	g := Group{Main: id, Tables: append([]Table{main}, joined...), Found: found, Packs: s.Packs}
	g.Links = FindLinks(g.Tables)
	for i := range g.Found {
		g.Found[i].Column = linkColumn(g, g.Found[i].Dataset)
	}
	return g, nil
}

func admittedJoins(ctx context.Context, s Sources, id string) ([]string, []FoundLink, error) {
	ids, found := joinedIDs(id, s)
	var keepIDs []string
	var keepFound []FoundLink
	for n, j := range ids {
		ok, err := s.Admits(ctx, j, "")
		if err != nil {
			return nil, nil, fmt.Errorf("join %s: %w", j, err)
		}
		if ok {
			keepIDs, keepFound = append(keepIDs, j), append(keepFound, found[n])
		}
	}
	return keepIDs, keepFound, nil
}

func joinedIDs(id string, s Sources) ([]string, []FoundLink) {
	ids := GroupJoins(id, s.Programs)
	var found []FoundLink
	for _, j := range ids {
		found = append(found, FoundLink{Dataset: j, NameMatch: NameMatch(j, id), Source: LinkProgram})
	}
	for _, c := range s.Confirmed {
		if c != id && !slices.Contains(ids, c) {
			ids = append(ids, c)
			found = append(found, FoundLink{Dataset: c, NameMatch: NameMatch(c, id), Source: LinkConfirmed})
		}
	}
	return ids, found
}

func linkColumn(g Group, id string) string {
	for _, l := range g.Links {
		if l.From == id || l.To == id {
			return l.Column
		}
	}
	return ""
}

// OwnKey narrows a key of several columns to the one that names the table's own rows, such as order_id for
// olist_orders out of order_id and customer_id: the other columns point at other tables, and a family links tables
// through single keys. A key with no such column stays as it is.
func OwnKey(id string, key []string) []string {
	if len(key) < 2 {
		return key
	}
	stem := ownStem(id)
	for _, k := range key {
		if p := plain(k); stem != "" && (p == stem+"id" || p == stem) {
			return []string{k}
		}
	}
	return key
}

// ownStem is the singular of a table id's last word: telco_cells reads cell, olist_order_reviews reads review.
func ownStem(id string) string {
	words := strings.Split(strings.ToLower(id), "_")
	w := words[len(words)-1]
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "xes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3:
		return w[:len(w)-1]
	}
	return w
}

func (t Table) Column(name string) (dataset.ColumnProfile, bool) {
	for ic := range t.Columns {
		c := &t.Columns[ic]
		if c.Name == name {
			return *c, true
		}
	}
	return dataset.ColumnProfile{}, false
}

// genericKey is a key name every table may use for its own rows, such as pk or id: the same name in another table is
// that table's own key, not a reference.
var genericKey = regexp.MustCompile(`(?i)^(pk|id|key|row_?id|index)$`)

func FindLinks(tables []Table) []Link {
	var out []Link
	for _, a := range tables {
		if len(a.Key) != 1 || genericKey.MatchString(a.Key[0]) || strings.HasPrefix(strings.ToLower(a.Key[0]), "fk_") {
			continue
		}
		for _, b := range tables {
			if _, ok := b.Column(a.Key[0]); ok && b.Dataset != a.Dataset {
				out = append(out, Link{From: b.Dataset, To: a.Dataset, Column: a.Key[0]})
			}
		}
	}
	return out
}

func (g Group) Table(id string) Table {
	for _, t := range g.Tables {
		if t.Dataset == id {
			return t
		}
	}
	return Table{}
}

func (t Table) names() []string {
	out := make([]string, 0, len(t.Columns))
	for i := range t.Columns {
		out = append(out, t.Columns[i].Name)
	}
	return out
}

func personalKinds(s dataset.Schema) map[string]string {
	out := map[string]string{}
	for _, p := range s.Personal {
		out[p.Column] = p.Kind
	}
	return out
}

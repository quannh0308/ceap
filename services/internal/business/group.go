// Package business mines notable facts from a dataset and the datasets
// linked to it, and turns the strongest facts into questions.
package business

import (
	"context"
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/packs"
	"github.com/quannh0308/ceap/services/internal/program"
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
}

type Link struct {
	From, To string
	Column   string
}

type Group struct {
	Main   string
	Tables []Table
	Links  []Link
	Model  *Model
	Found  []FoundLink
	Packs  []packs.Pack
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
	return Table{Dataset: id, Version: d.Version, Rows: d.RowCount, Key: d.Schema.EntityKey, Time: d.Schema.TimeColumn,
		Columns: cols, Notes: &Notes{About: d.Schema.Summary, Meaning: d.Schema.Meanings, PII: d.Schema.PIIColumns, Personal: personalKinds(d.Schema)}}, nil
}

func LoadGroup(ctx context.Context, s Sources, id string) (Group, error) {
	main, err := LoadTable(ctx, s, id)
	if err != nil {
		return Group{}, err
	}
	ids, found := joinedIDs(id, s)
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

func (t Table) Column(name string) (dataset.ColumnProfile, bool) {
	for ic := range t.Columns {
		c := &t.Columns[ic]
		if c.Name == name {
			return *c, true
		}
	}
	return dataset.ColumnProfile{}, false
}

func FindLinks(tables []Table) []Link {
	var out []Link
	for _, a := range tables {
		if len(a.Key) != 1 {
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

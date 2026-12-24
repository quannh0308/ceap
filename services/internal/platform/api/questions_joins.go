package api

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// joinLink is one outside table a family's story joins, with the column pairs it joins on.
type joinLink struct {
	from, to string
	pairs    []gen.GroupLinkJoin
}

// addJoinLinks lists, for any table, every outside table its family's story joins and every family whose story joins
// it, on both tables, with the join columns, whether or not the value-overlap finder found the link. A read that
// fails leaves the list as it was, never the page without its links.
func (s *Server) addJoinLinks(ctx context.Context, id string, out *gen.DatasetQuestions) {
	if s.deps.Home.Blobs == nil {
		return
	}
	links, err := s.storyJoins(ctx)
	if err != nil {
		slog.WarnContext(ctx, "reading the story joins for the links failed", "dataset", id, "error", err)
		return
	}
	if out.Links == nil {
		out.Links = &[]gen.GroupLink{}
	}
	for _, j := range links {
		switch id {
		case j.from:
			mergeJoin(out.Links, j.to, j.pairs, "The story joins this outside table.")
		case j.to:
			mergeJoin(out.Links, j.from, swapPairs(j.pairs), "A story joins this table as an outside table.")
		}
	}
	main, err := s.familyMain(ctx, id)
	if err == nil {
		s.recordSurfaceCheck(ctx, main, "links-"+id, "Tables and links", joinLinkHits(id, links, *out.Links))
	}
}

// storyJoins reads, for each family the caller may see, the loaded outside tables its story joins.
func (s *Server) storyJoins(ctx context.Context) ([]joinLink, error) {
	mains, err := s.familyMains(ctx)
	if err != nil {
		return nil, err
	}
	var out []joinLink
	for _, main := range mains {
		enriched, err := cube.ReadEnriched(ctx, s.deps.Home.Blobs, main)
		if err != nil || len(enriched) == 0 {
			continue
		}
		if f, _, err := s.loadFamily(ctx, main); err == nil {
			out = append(out, s.familyJoins(ctx, f, enriched)...)
		}
	}
	return out, nil
}

// familyMains are the main tables of the families the caller may see, sorted.
func (s *Server) familyMains(ctx context.Context) ([]string, error) {
	if s.deps.Catalog == nil {
		return nil, nil
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return nil, err
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return nil, err
	}
	mains := map[string]bool{}
	for i := range datasets {
		main := datasets[i].ID
		if p, ok := places[main]; ok {
			main = p.Main
		}
		mains[main] = true
	}
	return slices.Sorted(maps.Keys(mains)), nil
}

// familyJoins are the loaded outside tables one family's story joins, each with the story table's columns that join
// the source's join columns.
func (s *Server) familyJoins(ctx context.Context, f home.Family, enriched map[string]cube.Enriched) []joinLink {
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return nil
	}
	var out []joinLink
	for _, key := range slices.Sorted(maps.Keys(enriched)) {
		e := enriched[key]
		if !e.Ready() || e.Dataset == "" || e.Dataset == p.Dataset {
			continue
		}
		if pairs := joinPairs(p, f.Table(p.Dataset).Columns, e); len(pairs) > 0 {
			out = append(out, joinLink{from: p.Dataset, to: e.Dataset, pairs: pairs})
		}
	}
	return out
}

// joinPairs are the story table's columns that join each of a source's join columns.
func joinPairs(p cube.Plan, columns []dataset.ColumnProfile, e cube.Enriched) []gen.GroupLinkJoin {
	var pairs []gen.GroupLinkJoin
	for _, role := range slices.Sorted(maps.Keys(e.Source.Join)) {
		other := e.Source.Join[role]
		for i := range columns {
			if joinsOn(columns[i].Name, roleColumn(p, role), other) {
				pairs = append(pairs, gen.GroupLinkJoin{Column: columns[i].Name, Other: other})
			}
		}
	}
	return pairs
}

// roleColumn is the story table's column for a join role: the place the cube reads, or its time.
func roleColumn(p cube.Plan, role string) string {
	switch role {
	case "place":
		return p.Place
	case "time", "date":
		return p.Time
	}
	return ""
}

// joinsOn is whether a story column joins a source column: it is the column the story reads for that role, or its
// name, with case and underscores dropped, ends with the source column's name, as a pickup and a drop-off zone id both
// end with the lookup's zone id.
func joinsOn(column, roleCol, other string) bool {
	if column == roleCol && roleCol != "" {
		return true
	}
	squash := func(s string) string { return strings.ReplaceAll(strings.ToLower(s), "_", "") }
	o := squash(other)
	return roleCol != "" && len(o) >= 6 && strings.HasSuffix(squash(column), o)
}

func swapPairs(pairs []gen.GroupLinkJoin) []gen.GroupLinkJoin {
	out := make([]gen.GroupLinkJoin, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, gen.GroupLinkJoin{Column: p.Other, Other: p.Column})
	}
	return out
}

// mergeJoin adds a join to the link row of the other table, or a new join row when no link names it yet.
func mergeJoin(links *[]gen.GroupLink, other string, pairs []gen.GroupLinkJoin, reason string) {
	for i := range *links {
		l := &(*links)[i]
		if l.Dataset == other {
			l.Joins, l.Reason = &pairs, &reason
			return
		}
	}
	names := make([]string, 0, len(pairs))
	for _, p := range pairs {
		names = append(names, p.Column)
	}
	*links = append(*links, gen.GroupLink{Dataset: other, Column: strings.Join(slices.Compact(names), ", "), Source: gen.GroupLinkSourceJoin,
		Joins: &pairs, Reason: &reason})
}

// joinLinkHits are CEAP's own check that the Links of a table list every story join on it, with its join columns.
func joinLinkHits(id string, joins []joinLink, links []gen.GroupLink) []string {
	var hits []string
	for _, j := range joins {
		other := ""
		switch id {
		case j.from:
			other = j.to
		case j.to:
			other = j.from
		default:
			continue
		}
		if !slices.ContainsFunc(links, func(l gen.GroupLink) bool { return l.Dataset == other && l.Joins != nil && len(*l.Joins) > 0 }) {
			hits = append(hits, fmt.Sprintf("A story joins %s and %s, but the Links of %s do not list it with its join columns.", j.from, j.to, id))
		}
	}
	return hits
}

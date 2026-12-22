package api

import (
	"context"
	"regexp"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

var (
	finderTitle = regexp.MustCompile(`^The (\w+) finder on \S+$`)
	labelTitle  = regexp.MustCompile(`^label-(.+)-([A-Za-z0-9_]+)$`)
)

// familyRecipes lists the recipes of a family and of its other tables: a finder recipe is kept under the table its
// finder reads, which is not the family's main table when the story member is another table.
func (s *Server) familyRecipes(ctx context.Context, d RecipeDeps, id string) ([]mr.Summary, home.Family, error) {
	list, err := d.Store.List(ctx, id)
	if err != nil {
		return nil, home.Family{}, err
	}
	f, _, err := s.loadFamily(ctx, id)
	if err != nil {
		return list, home.Family{ID: id}, nil
	}
	for _, m := range f.Members {
		if m.Dataset == id || m.Dataset == f.ID {
			continue
		}
		more, err := d.Store.List(ctx, m.Dataset)
		if err != nil {
			return nil, f, err
		}
		list = append(list, more...)
	}
	return list, f, nil
}

// inFamily is whether a recipe kept under a table belongs to the family: the family itself or one of its tables.
func inFamily(f home.Family, table string) bool {
	return table == f.ID || slices.ContainsFunc(f.Members, func(m home.Member) bool { return m.Dataset == table })
}

// plainTitle reads a migrated recipe's raw title in words: a finder by what it finds, and an outcome by what it learns.
func plainTitle(f home.Family, title string) string {
	if m := finderTitle.FindStringSubmatch(title); m != nil {
		if t, ok := findings.Titles[m[1]]; ok {
			return t
		}
	}
	if title == cube.TipOutcome {
		return "Card rides that tip 20% of the fare or more"
	}
	if m := labelTitle.FindStringSubmatch(title); m != nil {
		for i := range f.Labels {
			if f.Labels[i].Dataset == m[1] && f.Labels[i].Column == m[2] {
				return home.LabelTitle(f, f.Labels[i])
			}
		}
	}
	return title
}

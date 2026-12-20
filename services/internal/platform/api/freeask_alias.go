package api

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
)

// askFamilyID is the family a free ask names: its own id, or a short name that starts exactly one family's id, as
// olist for olist_orders_full. A name no family or several families start with is not found, and the error lists the
// family ids the caller may ask.
func (s *Server) askFamilyID(ctx context.Context, id string) (string, error) {
	if s.deps.Catalog == nil || dataset.ValidateDatasetID(id) != nil {
		return id, nil
	}
	reach := access.ReachOf(ctx)
	datasets, err := s.deps.Catalog.ListDatasets(ctx, reach)
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(datasets, func(d dataset.Dataset) bool { return d.ID == id }) {
		return id, nil
	}
	places, err := s.placeTables(ctx, reach, datasets)
	if err != nil {
		return "", err
	}
	var mains []string
	for i := range datasets {
		main := datasets[i].ID
		if p, ok := places[main]; ok {
			main = p.Main
		}
		if !slices.Contains(mains, main) {
			mains = append(mains, main)
		}
	}
	slices.Sort(mains)
	var hits []string
	for _, m := range mains {
		if strings.HasPrefix(m, id+"_") {
			hits = append(hits, m)
		}
	}
	if len(hits) == 1 {
		return hits[0], nil
	}
	return "", fmt.Errorf("no family is called %s; ask one of %s: %w", id, strings.Join(mains, ", "), dataset.ErrNotFound)
}

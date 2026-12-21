package api

import (
	"context"
	"errors"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var ErrNoPairs = errors.New("the pair step found no matched pairs")

// familyPairs is the pair step of a zone-hour recipe version: the family's guidance pairs matched again with the
// recipe's own seed, stored once per recipe version.
type familyPairs struct {
	s     *Server
	store *mr.Store
}

func (p familyPairs) MakePairs(ctx context.Context, r mr.Recipe, recipeVersion int) error {
	pairs, err := p.s.recipePairs(ctx, r, recipeVersion)
	if err != nil {
		return err
	}
	return p.store.PutPairs(ctx, r.RecipeID, recipeVersion, pairs)
}

func (s *Server) recipePairs(ctx context.Context, r mr.Recipe, recipeVersion int) ([]mr.Pair, error) {
	if s.deps.Home.Blobs == nil || s.deps.FreeAsk.Athena.Client == nil {
		return nil, fmt.Errorf("%w: this stage keeps no blobs or has no Athena", ErrNoPairs)
	}
	f, _, err := s.loadFamily(ctx, r.Family)
	if err != nil {
		return nil, err
	}
	qs, plan, reason, err := s.familyAsked(ctx, f)
	if err != nil {
		return nil, err
	}
	if qs.Guidance == nil || qs.Guidance.DataEnd == "" {
		return nil, fmt.Errorf("%w: the family has no guidance window yet %s", ErrNoPairs, reason)
	}
	sources, err := cube.ReadEnriched(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return nil, err
	}
	near, ok := sources[cube.SourceNeighbours]
	if !ok || !near.Ready() {
		return nil, fmt.Errorf("%w: the zone neighbour table is not loaded, so touching zones could share a pair", ErrNoPairs)
	}
	var holidays []cube.Holiday
	if h, ok := sources[cube.SourceHolidays]; ok && h.Ready() {
		holidays = h.Holidays
	}
	rows, err := s.athenaRows(ctx, cube.RecipePairsSQL(plan, qs.Guidance.DataEnd))
	if err != nil {
		return nil, err
	}
	matched, _, _ := cube.RecipePairs(rows, near.Zones, holidays, near.Pairs, fmt.Sprintf("%s/%d", r.RecipeID, recipeVersion))
	if len(matched) == 0 {
		return nil, fmt.Errorf("%w: fewer than %d weeks of data in the window", ErrNoPairs, cube.PairWeeks)
	}
	out := make([]mr.Pair, 0, len(matched))
	for _, m := range matched {
		out = append(out, mr.Pair{Treated: m.Treated, Held: m.Held})
	}
	return out, nil
}

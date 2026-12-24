package api

import (
	"context"
	"fmt"
	"os"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// GetRecipeModel reads one model version with how it was made; a version stored before milestone 51 reads "not recorded".
func (s *Server) GetRecipeModel(ctx context.Context, req gen.GetRecipeModelRequestObject) (gen.GetRecipeModelResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	m, err := d.Store.GetModel(ctx, req.Rid, req.Version)
	if err != nil {
		return nil, err
	}
	v, err := d.Store.GetVersion(ctx, req.Rid, m.RecipeVersion)
	if err != nil {
		return nil, err
	}
	r, err := v.Recipe()
	if err != nil {
		return nil, err
	}
	if !inFamily(s.recipeFamily(ctx, req.Id), r.Family) {
		return nil, fmt.Errorf("recipe %s in %s: %w", req.Rid, req.Id, mr.ErrNotFound)
	}
	return gen.GetRecipeModel200JSONResponse{Version: m.Version, RecipeVersion: m.RecipeVersion, Ref: m.Ref, Passed: m.Passed,
		TrainedAt: m.TrainedAt, Made: m.Words()}, nil
}

// GetDataLineage lists the model versions of the family's recipes that learned from one data version.
func (s *Server) GetDataLineage(ctx context.Context, req gen.GetDataLineageRequestObject) (gen.GetDataLineageResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	found, err := d.Store.LineageOf(ctx, req.Params.Table, req.Params.Version)
	if err != nil {
		return nil, err
	}
	f := s.recipeFamily(ctx, req.Id)
	out := gen.DataLineage{Table: req.Params.Table, DataVersion: req.Params.Version, Models: []gen.DataLineageModel{}}
	for _, l := range found {
		if v, err := d.Store.GetVersion(ctx, l.RecipeID, 1); err != nil || !recipeIn(v, f) {
			continue
		}
		at := l.At
		out.Models = append(out.Models, gen.DataLineageModel{Ref: l.Ref, RecipeId: l.RecipeID, ModelVersion: l.ModelVersion, At: &at})
	}
	return gen.GetDataLineage200JSONResponse(out), nil
}

func recipeIn(v mr.Version, f home.Family) bool {
	r, err := v.Recipe()
	return err == nil && inFamily(f, r.Family)
}

// GetComputeSettings reads the stage compute budget the owner set; the quota lines come from the preflight's reads.
func (s *Server) GetComputeSettings(_ context.Context, _ gen.GetComputeSettingsRequestObject) (gen.GetComputeSettingsResponseObject, error) {
	out := gen.ComputeSettings{Quotas: []gen.QuotaLine{}}
	if v := org.ReadStageComputeUSD(os.Getenv); v > 0 {
		out.ComputeUsd = &v
	}
	return gen.GetComputeSettings200JSONResponse(out), nil
}

func inputKindsOf(r mr.Recipe) *[]gen.RecipeDetailInputKinds {
	kinds := []gen.RecipeDetailInputKinds{}
	for _, k := range r.InputKindsOf() {
		kinds = append(kinds, gen.RecipeDetailInputKinds(k))
	}
	return &kinds
}

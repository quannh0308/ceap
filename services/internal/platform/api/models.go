package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type ModelDeps struct {
	Registry registry.Registry
	Trainer  registry.WorkflowStarter
}

func (s *Server) GetModel(ctx context.Context, req gen.GetModelRequestObject) (gen.GetModelResponseObject, error) {
	view, err := registry.DescribeModel(ctx, s.deps.Models.Registry, req.Name)
	if err != nil {
		return nil, err
	}
	out := gen.Model{Name: view.Name, Program: view.Program, Versions: make([]gen.ModelVersion, len(view.Versions))}
	for i := range view.Versions {
		out.Versions[i] = convertModelVersion(&view.Versions[i])
	}
	if view.Champion != nil {
		champion := convertModelVersion(view.Champion)
		out.Champion = &champion
	}
	return gen.GetModel200JSONResponse(out), nil
}

func (s *Server) PostModelTraining(ctx context.Context, req gen.PostModelTrainingRequestObject) (gen.PostModelTrainingResponseObject, error) {
	id, err := registry.StartTraining(ctx, s.deps.Catalog, s.deps.Models.Trainer, req.Name)
	if err != nil {
		return nil, err
	}
	return gen.PostModelTraining202JSONResponse{ExecutionId: id}, nil
}

func convertModelVersion(v *registry.Version) gen.ModelVersion {
	m := v.Metrics
	return gen.ModelVersion{
		Version: v.Version, Status: gen.ModelVersionStatus(v.Status), TrainedAt: v.TrainedAt,
		Metrics: gen.ModelMetrics{
			K: m.K, ValueAtBudget: m.ValueAtBudget, ChampionValue: m.ChampionValue, GainAtBudget: m.GainAtBudget,
			PrecisionAtK: m.PrecisionAtK, Auc: m.AUC, ReplayAuc: m.ReplayAUC,
		},
		Reason: optionalText(v.Reason),
		Recipe: decodeAs[gen.Recipe](registry.RenameOldKeys([]byte(v.Recipe))),
		Trust:  decodeAs[gen.ModelTrust](registry.RenameOldKeys([]byte(v.Trust))),
	}
}

func decodeAs[T any](raw []byte) *T {
	var out T
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return &out
}

func mapModelError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, registry.ErrModelNotFound):
		body.Code = "model_not_found"
		return http.StatusNotFound, body, true
	case errors.Is(err, registry.ErrTrainingInProgress):
		body.Code = "training_in_progress"
		return http.StatusConflict, body, true
	}
	return 0, body, false
}

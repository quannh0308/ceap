package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

const notBuiltCode = "not_built"

func notBuilt(what string) gen.NotImplementedJSONResponse {
	return gen.NotImplementedJSONResponse{Code: notBuiltCode, Message: what + " is not built yet", Details: []any{}}
}

func (s *Server) GetModelFindings(context.Context, gen.GetModelFindingsRequestObject) (gen.GetModelFindingsResponseObject, error) {
	return gen.GetModelFindings501JSONResponse{NotImplementedJSONResponse: notBuilt("what the models found")}, nil
}

func (s *Server) GetHypotheses(context.Context, gen.GetHypothesesRequestObject) (gen.GetHypothesesResponseObject, error) {
	return gen.GetHypotheses501JSONResponse{NotImplementedJSONResponse: notBuilt("the tested ideas")}, nil
}

func (s *Server) GetModelPage(context.Context, gen.GetModelPageRequestObject) (gen.GetModelPageResponseObject, error) {
	return gen.GetModelPage501JSONResponse{NotImplementedJSONResponse: notBuilt("the model page")}, nil
}

func (s *Server) StartModelRun(context.Context, gen.StartModelRunRequestObject) (gen.StartModelRunResponseObject, error) {
	return gen.StartModelRun501JSONResponse{NotImplementedJSONResponse: notBuilt("a run for an older version")}, nil
}

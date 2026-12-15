package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/api/gen"
)

var errBrainPending = errors.New("milestone 36 brain is not built yet")

func (s *Server) GetDataBrain(context.Context, gen.GetDataBrainRequestObject) (gen.GetDataBrainResponseObject, error) {
	return nil, errBrainPending
}

func (s *Server) StartBrainLearning(context.Context, gen.StartBrainLearningRequestObject) (gen.StartBrainLearningResponseObject, error) {
	return nil, errBrainPending
}

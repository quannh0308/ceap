package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func (s *Server) GetPeakFeePolicy(context.Context, gen.GetPeakFeePolicyRequestObject) (gen.GetPeakFeePolicyResponseObject, error) {
	return gen.GetPeakFeePolicy501JSONResponse{NotImplementedJSONResponse: notBuilt("the peak fee policy")}, nil
}

func (s *Server) SetPeakFeePolicy(context.Context, gen.SetPeakFeePolicyRequestObject) (gen.SetPeakFeePolicyResponseObject, error) {
	return gen.SetPeakFeePolicy501JSONResponse{NotImplementedJSONResponse: notBuilt("the peak fee policy")}, nil
}

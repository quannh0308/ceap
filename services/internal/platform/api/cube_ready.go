package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const CubeReadyType = "CubeReady"

type CubeReadyEvent struct {
	Dataset   string `json:"dataset"`
	Version   int    `json:"version"`
	Family    string `json:"family"`
	CubeRunID string `json:"cubeRunId"`
}

func (s *Server) sendCubeReady(ctx context.Context, p cube.Plan, runID string) error {
	if s.deps.Events == nil {
		return nil
	}
	family, err := s.familyMain(ctx, p.Dataset)
	if err != nil {
		return err
	}
	return s.deps.Events.Publish(ctx, CubeReadyType, CubeReadyEvent{Dataset: p.Dataset, Version: p.Version, Family: family, CubeRunID: runID})
}

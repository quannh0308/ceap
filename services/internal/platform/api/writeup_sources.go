package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

// RunsFlows draws a family's live flows for the hourly runs snapshot, as the system with the engineer view and
// without the page's cache.
func (s *Server) RunsFlows(ctx context.Context, family string) (pipeline.Flows, error) {
	in, err := s.readFlowInput(ctx, family, true)
	if err != nil {
		return pipeline.Flows{}, err
	}
	return pipeline.ReadFlows(ctx, s.flowLive(), &in), nil
}

// FamilyMembers are the dataset ids of a family's tables, the main table first, for the cost reader.
func (s *Server) FamilyMembers(ctx context.Context, family string) ([]string, error) {
	f, _, err := s.loadFamily(ctx, family)
	if err != nil {
		return nil, err
	}
	out := []string{f.ID}
	for _, m := range f.Members {
		out = append(out, m.Dataset)
	}
	return out, nil
}

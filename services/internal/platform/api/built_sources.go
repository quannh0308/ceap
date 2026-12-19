package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/understand/built"
)

type builtFamilies struct{ s *Server }

// Family reads the family's datasets with their ready versions and row nouns.
func (b builtFamilies) Family(ctx context.Context, id string) (built.Family, error) {
	f, _, err := b.s.loadFamily(ctx, id)
	if err != nil {
		return built.Family{}, err
	}
	out := built.Family{ID: f.ID}
	for _, m := range f.Members {
		out.Datasets = append(out.Datasets, built.Dataset{ID: m.Dataset, Version: m.Version, Nouns: built.Nouns{Row: f.Nouns[m.Dataset]}})
	}
	return out, nil
}

type builtFlows struct{ s *Server }

// ReadFlows reads the family's flows with the engineer names.
func (b builtFlows) ReadFlows(ctx context.Context, family string) (pipeline.Flows, error) {
	in, err := b.s.readFlowInput(ctx, family, true)
	if err != nil {
		return pipeline.Flows{}, err
	}
	return pipeline.ReadFlows(ctx, b.s.flowLive(), &in), nil
}

// wireBuilt gives the built snapshot the server's family and flows readers and makes it the hourly built writer.
func (s *Server) wireBuilt() {
	snap := s.deps.Writeup.Snapshots
	if snap == nil {
		return
	}
	snap.Families, snap.Engineer = builtFamilies{s}, built.FlowsEngineer{Flows: builtFlows{s}}
	s.deps.Writeup.Built = snap
}

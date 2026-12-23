package api

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// familyFlows draws the flows of a family once per cache window, for the Flows page and the Pipeline run lines.
func (s *Server) familyFlows(ctx context.Context, id string, engineer bool) (gen.Flows, error) {
	key := fmt.Sprintf("%s|%s|%t", s.cfg.Stage, id, engineer)
	if out, ok := s.flows.read(key, s.deps.Now()); ok {
		return out, nil
	}
	in, err := s.readFlowInput(ctx, id, engineer)
	if err != nil {
		return gen.Flows{}, err
	}
	out := convertFlows(in.Family.ID, pipeline.ReadFlows(ctx, s.flowLive(), &in), engineer)
	skipUnreached(&out)
	shareReasons(&out)
	s.checkFlows(ctx, in.Family.ID, out, in.Recipes)
	s.flows.keep(key, s.deps.Now(), out)
	return out, nil
}

// flowTimes keys each flow's title, first trigger, last and next run by its kind.
func flowTimes(fs gen.Flows) map[string]pipeline.FlowTimes {
	out := map[string]pipeline.FlowTimes{}
	for i := range fs.Flows {
		f := &fs.Flows[i]
		if _, seen := out[f.Kind]; seen {
			continue
		}
		t := pipeline.FlowTimes{Title: f.Title}
		if len(f.Triggers) > 0 {
			t.Trigger = f.Triggers[0].Words
		}
		if f.LastRun != nil {
			t.Last = f.LastRun.At
		}
		if f.NextRun != nil {
			t.Next = *f.NextRun
		}
		out[f.Kind] = t
	}
	return out
}

// pipelineRuns reads the flow times for the Pipeline run lines; a flows read that fails leaves the run lines without
// times, never the page without its steps.
func (s *Server) pipelineRuns(ctx context.Context, id string) map[string]pipeline.FlowTimes {
	engineer, err := canAdminister(ctx, id)
	if err == nil {
		var fs gen.Flows
		if fs, err = s.familyFlows(ctx, id, engineer); err == nil {
			return flowTimes(fs)
		}
	}
	slog.WarnContext(ctx, "reading the flows for the run lines failed", "dataset", id, "error", err)
	return map[string]pipeline.FlowTimes{}
}

func convertStepRuns(r pipeline.StepRuns) *gen.StepRuns {
	out := &gen.StepRuns{Starts: gen.StepRunsStarts(r.Starts), Words: r.Words, Flow: optional(r.Flow), Trigger: optional(r.Trigger), Next: optional(r.Next)}
	if !r.Last.IsZero() {
		last := r.Last
		out.Last = &last
	}
	return out
}

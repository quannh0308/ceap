package api

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// finishedFlowSteps lists the steps of a flow whose run finished that still read Not started: a finished flow's steps
// are each done, skipped with a reason or failed.
func finishedFlowSteps(f *gen.Flow) []string {
	ran, running := false, false
	for _, st := range f.Steps {
		switch st.State {
		case gen.FlowStepStateDone, gen.FlowStepStateFailed, gen.FlowStepStateSkipped:
			ran = true
		case gen.FlowStepStateRunning, gen.FlowStepStateWaitingForYou:
			running = true
		}
	}
	if !ran || running || f.LastRun == nil {
		return nil
	}
	var out []string
	for _, st := range f.Steps {
		if st.State == gen.FlowStepStateNotStarted {
			out = append(out, st.Name)
		}
	}
	return out
}

// checkFlows is CEAP's own check of the Pipeline it is about to serve, on any family: a flow whose run finished shows
// no Not started step. The hits are recorded under the family, where its Quality page shows them.
func (s *Server) checkFlows(ctx context.Context, family string, fs gen.Flows) {
	store := s.deps.Recipes.Store
	if store == nil {
		return
	}
	var hits []string
	for i := range fs.Flows {
		f := &fs.Flows[i]
		if f.Test != nil && *f.Test || f.Hidden != nil && *f.Hidden {
			continue
		}
		if steps := finishedFlowSteps(f); len(steps) > 0 {
			hits = append(hits, fmt.Sprintf("The flow %q finished, but %s still read Not started.", f.Title, strings.Join(steps, ", ")))
		}
	}
	var err error
	if len(hits) == 0 {
		err = store.DeletePageCheck(ctx, family, "pipeline")
	} else {
		err = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: "pipeline", Title: "Pipeline", Hits: hits, At: s.deps.Now().UTC(), Kind: "surface"})
	}
	if err != nil {
		slog.WarnContext(ctx, "pipeline check not recorded", "family", family, "error", err)
	}
}

// skipUnreached marks the steps a finished flow run never reached as skipped, with the reason in words, so a flow
// that finished shows each step done, skipped or failed.
func skipUnreached(fs *gen.Flows) {
	for i := range fs.Flows {
		f := &fs.Flows[i]
		if len(finishedFlowSteps(f)) == 0 {
			continue
		}
		for j := range f.Steps {
			st := &f.Steps[j]
			if st.State == gen.FlowStepStateNotStarted {
				reason := "The last run finished without this step: the steps before it gave it nothing to work on."
				st.State, st.Reason = gen.FlowStepStateSkipped, &reason
			}
		}
	}
}

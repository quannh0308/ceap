package api

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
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
// no Not started step, and a flow listed as one CEAP runs is one that runs. The hits are recorded under the family,
// where its Quality page shows them.
func (s *Server) checkFlows(ctx context.Context, family string, fs gen.Flows, recipes []pipeline.RecipeFlow) {
	refused, drafts := refusedFlows(recipes), draftFlows(recipes)
	var hits []string
	for i := range fs.Flows {
		f := &fs.Flows[i]
		if f.Test != nil && *f.Test || f.Hidden != nil && *f.Hidden {
			continue
		}
		hits = append(hits, flowHits(f, refused, drafts)...)
	}
	s.recordSurfaceCheck(ctx, family, "pipeline", "Pipeline", hits)
}

// flowHits are the check's hits on one flow the Pipeline lists with the real ones.
func flowHits(f *gen.Flow, refused map[string]string, drafts map[string]bool) []string {
	var hits []string
	if f.State == gen.FlowStateLive && drafts[f.Id] {
		hits = append(hits, fmt.Sprintf("The flow %q is listed with the flows CEAP runs, but its recipe is not live, so it does not run.", f.Title))
	}
	if steps := finishedFlowSteps(f); len(steps) > 0 {
		hits = append(hits, fmt.Sprintf("The flow %q finished, but %s still read Not started.", f.Title, strings.Join(steps, ", ")))
	}
	if strings.HasPrefix(f.Kind, "recipe") {
		hits = append(hits, stepLeakHits(f)...)
	}
	hits = append(hits, repeatedReasonHits(f)...)
	if why, ok := refused[f.Id]; ok && !allRefused(f) {
		hits = append(hits, fmt.Sprintf("CEAP refused the last run of the flow %q (%s), but its steps do not read Refused.", f.Title, why))
	}
	return hits
}

// recordSurfaceCheck records the hits of CEAP's own check of one page under the family, where its Quality page shows
// them, and clears an earlier record when the page reads well again.
func (s *Server) recordSurfaceCheck(ctx context.Context, family, id, title string, hits []string) {
	store := s.deps.Recipes.Store
	if store == nil {
		return
	}
	var err error
	if len(hits) == 0 {
		err = store.DeletePageCheck(ctx, family, id)
	} else {
		err = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: title, Hits: hits, At: s.deps.Now().UTC(), Kind: "surface"})
	}
	if err != nil {
		slog.WarnContext(ctx, "page check not recorded", "family", family, "page", id, "error", err)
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

// repeatedReasonHits finds a reason a flow's steps say again and again, which a reader then reads once per step.
func repeatedReasonHits(f *gen.Flow) []string {
	count := map[string]int{}
	for _, st := range f.Steps {
		if st.Reason != nil && *st.Reason != "" {
			count[*st.Reason]++
		}
	}
	var hits []string
	for _, reason := range slices.Sorted(maps.Keys(count)) {
		if n := count[reason]; n > 1 {
			hits = append(hits, fmt.Sprintf("The flow %q says one reason %d times, once per step: %q.", f.Title, n, reason))
		}
	}
	return hits
}

func andList(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// refusedFlows are the train flows of the family's recipes whose last run CEAP refused, by flow id, with the reason
// from the run's own refusal record.
func refusedFlows(recipes []pipeline.RecipeFlow) map[string]string {
	out := map[string]string{}
	for i := range recipes {
		if r := &recipes[i]; r.Refused != "" {
			out[pipeline.RecipeFlowID(mr.FlowTrain, r.ID)] = r.Refused
		}
	}
	return out
}

// draftFlows are the flows of the family's recipes that are not live yet, by flow id: none of them runs until a person
// accepts its recipe.
func draftFlows(recipes []pipeline.RecipeFlow) map[string]bool {
	out := map[string]bool{}
	for i := range recipes {
		if r := &recipes[i]; r.Draft {
			for _, flow := range []string{mr.FlowTrain, mr.FlowScore, mr.FlowExperiment, "events"} {
				out[pipeline.RecipeFlowID(flow, r.ID)] = true
			}
		}
	}
	return out
}

func allRefused(f *gen.Flow) bool {
	for _, st := range f.Steps {
		if st.State != gen.FlowStepStateRefused {
			return false
		}
	}
	return len(f.Steps) > 0
}

// stepLeakHits are the raw forms and doubled phrases left in the words a recipe flow's steps show.
func stepLeakHits(f *gen.Flow) []string {
	var hits []string
	for _, st := range f.Steps {
		for _, line := range []*string{st.Text, st.Reason} {
			if line == nil {
				continue
			}
			for _, l := range plain.PageLeaks(*line) {
				hits = append(hits, fmt.Sprintf("The flow %q step %q shows a %s, %q.", f.Title, st.Name, l.Kind, l.Text))
			}
		}
	}
	return hits
}

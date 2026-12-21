package api

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

const (
	maxHomeReads      = 80
	homeReadsInFlight = 24
)

// GetHomeReads reads every part the Home page lists in one call, through the guard, so each part keeps its own access check.
func (s *Server) GetHomeReads(ctx context.Context, req gen.GetHomeReadsRequestObject) (gen.GetHomeReadsResponseObject, error) {
	p := req.Params
	for field, ids := range map[string]*[]string{"pipelines": p.Pipelines, "insights": p.Insights, "needs": p.Needs, "proposals": p.Proposals} {
		if ids != nil && len(*ids) > maxHomeReads {
			return nil, &dataset.FieldError{Field: field, Reason: "lists at most 80 ids"}
		}
	}
	reads := s.reads
	if reads == nil {
		reads = s
	}
	slots := make(chan struct{}, homeReadsInFlight)
	var wg sync.WaitGroup
	var out gen.HomeReads
	wg.Add(4)
	go func() {
		defer wg.Done()
		out.Pipelines = gather(ctx, slots, "pipeline", p.Pipelines, pipelineOf(ctx, reads))
	}()
	go func() {
		defer wg.Done()
		out.Insights, out.Steady = splitGrown(gather(ctx, slots, "insights", p.Insights, grownOf(ctx, reads)))
	}()
	go func() { defer wg.Done(); out.Needs = gather(ctx, slots, "needs", p.Needs, needsOf(ctx, reads)) }()
	go func() {
		defer wg.Done()
		out.Proposals = gather(ctx, slots, "proposals", p.Proposals, proposalsOf(ctx, reads))
	}()
	wg.Wait()
	return gen.GetHomeReads200JSONResponse(out), nil
}

// errNotRead is a part whose read answered with something other than its success response.
var errNotRead = errors.New("the read did not succeed")

func pipelineOf(ctx context.Context, reads gen.StrictServerInterface) func(string) (gen.Pipeline, error) {
	return func(id string) (gen.Pipeline, error) {
		resp, err := reads.GetPipeline(ctx, gen.GetPipelineRequestObject{Id: id})
		r, ok := resp.(gen.GetPipeline200JSONResponse)
		return gen.Pipeline(r), readError(ok, err)
	}
}

// growthFactor is how far a finding must grow over its previous version for Home to list it; the web's
// findGrowthItems uses the same factor.
const growthFactor = 1.5

type grownRead struct {
	id       string
	insights *gen.DatasetInsights
}

// grownOf reads a dataset's findings, which are cheap, and its insights, which build the story, only when a finding
// grew past growthFactor times its previous version's: a steady dataset gives Home nothing to list.
func grownOf(ctx context.Context, reads gen.StrictServerInterface) func(string) (grownRead, error) {
	return func(id string) (grownRead, error) {
		resp, err := reads.GetDataset(ctx, gen.GetDatasetRequestObject{Id: id})
		d, ok := resp.(gen.GetDataset200JSONResponse)
		if failed := readError(ok, err); failed != nil {
			return grownRead{}, failed
		}
		if d.Findings == nil || !slices.ContainsFunc(*d.Findings, grew) {
			return grownRead{id: id}, nil
		}
		full, err := reads.GetDatasetInsights(ctx, gen.GetDatasetInsightsRequestObject{Id: id})
		r, ok := full.(gen.GetDatasetInsights200JSONResponse)
		insights := gen.DatasetInsights(r)
		return grownRead{id: id, insights: &insights}, readError(ok, err)
	}
}

func grew(f gen.Finding) bool {
	return f.Previous != nil && *f.Previous > 0 && float64(f.Failing) > float64(*f.Previous)*growthFactor
}

// splitGrown parts the insights reads into the full insights of datasets with a grown finding and the ids of the rest.
func splitGrown(grown []grownRead) (insights []gen.DatasetInsights, steady []string) {
	insights, steady = []gen.DatasetInsights{}, []string{}
	for _, g := range grown {
		if g.insights == nil {
			steady = append(steady, g.id)
		} else {
			insights = append(insights, *g.insights)
		}
	}
	return insights, steady
}

func needsOf(ctx context.Context, reads gen.StrictServerInterface) func(string) (gen.DataNeeds, error) {
	return func(id string) (gen.DataNeeds, error) {
		resp, err := reads.ListDataNeeds(ctx, gen.ListDataNeedsRequestObject{Id: id})
		r, ok := resp.(gen.ListDataNeeds200JSONResponse)
		return gen.DataNeeds(r), readError(ok, err)
	}
}

func proposalsOf(ctx context.Context, reads gen.StrictServerInterface) func(string) (gen.DataProposals, error) {
	return func(id string) (gen.DataProposals, error) {
		resp, err := reads.ListDataProposals(ctx, gen.ListDataProposalsRequestObject{Id: id})
		r, ok := resp.(gen.ListDataProposals200JSONResponse)
		return gen.DataProposals(r), readError(ok, err)
	}
}

func readError(ok bool, err error) error {
	if err == nil && !ok {
		return errNotRead
	}
	return err
}

// gather reads each id once, at most homeReadsInFlight at a time across the parts, and keeps the parts that read; a
// refused or failed id is left out, and logged.
func gather[T any](ctx context.Context, slots chan struct{}, part string, ids *[]string, read func(id string) (T, error)) []T {
	out := []T{}
	if ids == nil {
		return out
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, id := range slices.Compact(slices.Sorted(slices.Values(*ids))) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			slots <- struct{}{}
			v, err := read(id)
			<-slots
			if err != nil {
				slog.InfoContext(ctx, "home_read_skipped", "part", part, "id", id, "error", err.Error())
				return
			}
			mu.Lock()
			out = append(out, v)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

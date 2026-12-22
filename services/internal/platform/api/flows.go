package api

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	flowsCacheFor  = 10 * time.Second
	factsCacheFor  = 60 * time.Second
	factsStaleFor  = 10 * time.Minute
	flowRunsRead   = 30
	flowVersionsRd = 10
)

type flowsCache struct {
	mu         sync.Mutex
	items      map[string]cachedFlows
	facts      map[string]cachedFacts
	refreshing map[string]bool
}

func newFlowsCache() *flowsCache {
	return &flowsCache{items: map[string]cachedFlows{}, facts: map[string]cachedFacts{}, refreshing: map[string]bool{}}
}

type cachedFacts struct {
	at time.Time
	in pipeline.Input
}

// readFacts keeps a family's facts and model health: they change with a load or a learn, while the run records,
// versions and AWS state behind the flows are read every 10 seconds. Facts older than 60 seconds are served once more
// while one refresh runs in the background, because a facts read takes 3 to 10 seconds; facts older than 10 minutes
// are read again before the answer.
func (c *flowsCache) readFacts(key string, now time.Time, read func() (pipeline.Input, error)) (pipeline.Input, error) {
	if c == nil {
		return read()
	}
	c.mu.Lock()
	hit, ok := c.facts[key]
	age := now.Sub(hit.at)
	refresh := ok && age >= factsCacheFor && age < factsStaleFor && !c.refreshing[key]
	if refresh {
		c.refreshing[key] = true
	}
	c.mu.Unlock()
	switch {
	case refresh:
		go c.refreshFacts(key, now, read)
		return hit.in, nil
	case ok && age < factsStaleFor:
		return hit.in, nil
	}
	in, err := read()
	if err != nil {
		return in, err
	}
	c.keepFacts(key, now, in)
	return in, nil
}

func (c *flowsCache) refreshFacts(key string, now time.Time, read func() (pipeline.Input, error)) {
	in, err := read()
	c.mu.Lock()
	delete(c.refreshing, key)
	c.mu.Unlock()
	if err != nil {
		slog.Warn("refresh flow facts failed", "key", key, "error", err)
		return
	}
	c.keepFacts(key, now, in)
}

func (c *flowsCache) keepFacts(key string, now time.Time, in pipeline.Input) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.facts[key] = cachedFacts{at: now, in: in}
}

type cachedFlows struct {
	at  time.Time
	out gen.Flows
}

func (c *flowsCache) read(key string, now time.Time) (gen.Flows, bool) {
	if c == nil {
		return gen.Flows{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	hit, ok := c.items[key]
	return hit.out, ok && now.Sub(hit.at) < flowsCacheFor
}

func (c *flowsCache) keep(key string, now time.Time, out gen.Flows) {
	if c == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items[key] = cachedFlows{at: now, out: out}
}

// GetFlows draws the flows of a family from its records and read-only AWS calls. Engineer fields reach only a caller
// with administer on the dataset's owning unit; the server decides it.
func (s *Server) GetFlows(ctx context.Context, req gen.GetFlowsRequestObject) (gen.GetFlowsResponseObject, error) {
	engineer, err := canAdminister(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out, err := s.familyFlows(ctx, req.Id, engineer)
	if err != nil {
		return nil, err
	}
	return gen.GetFlows200JSONResponse(out), nil
}

func (s *Server) flowLive() pipeline.Live {
	if s.deps.Flows == nil {
		return noLive{}
	}
	return s.deps.Flows
}

// canAdminister says whether the caller holds administer on the dataset; a call outside the guard is the system.
func canAdminister(ctx context.Context, id string) (bool, error) {
	d, err := access.ReachOf(ctx).Decide(ctx, access.Object{Kind: "dataset", ID: id}, org.Administer)
	if err != nil {
		return false, fmt.Errorf("decide the engineer view of %s: %w", id, err)
	}
	return d.Allow, nil
}

// readFlowInput reads the family's facts, its versions and its programs in parallel.
func (s *Server) readFlowInput(ctx context.Context, id string, engineer bool) (pipeline.FlowInput, error) {
	main, err := s.familyMain(ctx, id)
	if err != nil {
		return pipeline.FlowInput{}, err
	}
	var pin pipeline.Input
	var versions []dataset.Dataset
	var programs []pipeline.ProgramFlow
	errs := make([]error, 3)
	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		pin, errs[0] = s.flows.readFacts(main+"|"+s.deps.Actor(ctx), s.deps.Now(), func() (pipeline.Input, error) { return s.readPipelineInput(context.WithoutCancel(ctx), id) })
	}()
	go func() { defer wg.Done(); versions, errs[1] = s.readFlowVersions(ctx, main) }()
	go func() { defer wg.Done(); programs, errs[2] = s.readFlowPrograms(ctx, main) }()
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		return pipeline.FlowInput{}, err
	}
	in := pipeline.FlowInput{Stage: s.cfg.Stage, Family: pin.Facts.Family, Actions: pin.Actions, StatusOn: pin.Facts.StatusOn, Versions: versions, Programs: programs,
		Brain: pin.Brain, Learned: pin.Learned, Accepted: pin.Facts.Accepted, Engineer: engineer, Now: s.deps.Now()}
	in.Health = pipeline.HealthCards(ctx, &pin)
	in.Mined = len(pin.Facts.Questions) > 0
	in.Cube, in.CubeReason = s.cubeState(ctx, pin.Facts.Family)
	in.Scored = s.latestScore(ctx, pin.Facts.Family)
	in.Finders = s.finderRuns(ctx, pin.Facts.Family)
	in.Recipes = s.recipeFlows(ctx, id)
	return in, nil
}

// finderRuns is the newest run of each model finder, read from the stored findings card; a card that cannot be read
// leaves the flow out.
func (s *Server) finderRuns(ctx context.Context, f home.Family) []pipeline.FinderRun {
	card, ok, err := s.readModelFindings(ctx, f)
	if err != nil || !ok {
		return nil
	}
	out := make([]pipeline.FinderRun, 0, len(card.Runs))
	for _, r := range card.Runs {
		at, _ := time.Parse(time.RFC3339, r.At)
		out = append(out, pipeline.FinderRun{Finder: r.Finder, State: r.State, At: at})
	}
	return out
}

// latestScore is the newest champion score run of the family's models, as What CEAP learned shows it.
func (s *Server) latestScore(ctx context.Context, f home.Family) pipeline.ScoreRun {
	var out pipeline.ScoreRun
	b, err := s.readBrain(ctx, f, nil, time.Time{})
	if err != nil {
		return out
	}
	for i := range b.Models {
		c := b.Models[i].Card
		if c == nil || c.Scores == nil || c.Scores.ScoredAt == nil {
			continue
		}
		if sc := c.Scores; sc.ScoredAt.After(out.At) {
			out = pipeline.ScoreRun{At: *sc.ScoredAt, Rows: derefInt64(sc.Scored), Version: derefInt(sc.DataVersion)}
		}
	}
	return out
}

func derefInt64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}

// cubeState is the cube state of the family's story member on its newest version, or "" when it never ran.
func (s *Server) cubeState(ctx context.Context, f home.Family) (status, reason string) {
	if s.deps.Home.Blobs == nil {
		return "", ""
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		return "skipped", noShape
	}
	st, found, err := cube.ReadState(ctx, s.deps.Home.Blobs, p.Dataset, p.Version)
	if err != nil || !found {
		return "", ""
	}
	if st.Status == cube.StatusBuilding && !st.Running(s.deps.Now()) {
		return "failed", "the build stopped before it ended"
	}
	return st.Status, st.Reason
}

func (s *Server) readFlowVersions(ctx context.Context, id string) ([]dataset.Dataset, error) {
	if s.deps.DatasetVersions == nil {
		return nil, nil
	}
	all, err := s.deps.DatasetVersions.ListDatasetVersions(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("list versions of %s: %w", id, err)
	}
	slices.SortFunc(all, func(a, b dataset.Dataset) int { return cmp.Compare(b.Version, a.Version) })
	return all[:min(flowVersionsRd, len(all))], nil
}

// readFlowPrograms reads the programs of the family that the caller reaches, with their schedule, holdout and runs.
func (s *Server) readFlowPrograms(ctx context.Context, id string) ([]pipeline.ProgramFlow, error) {
	if s.deps.Catalog == nil {
		return nil, nil
	}
	versions, err := s.deps.Catalog.ListPrograms(ctx, access.ReachOf(ctx))
	if err != nil {
		return nil, fmt.Errorf("list programs of %s: %w", id, err)
	}
	var out []pipeline.ProgramFlow
	for i := range versions {
		v := &versions[i]
		if v.DatasetID != id {
			continue
		}
		b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
		if len(problems) > 0 {
			slog.WarnContext(ctx, "program spec does not parse", "program", v.ID)
		}
		runs, err := s.deps.Catalog.ListProgramRuns(ctx, v.ID, flowRunsRead)
		if err != nil {
			return nil, fmt.Errorf("list runs of %s: %w", v.ID, err)
		}
		out = append(out, pipeline.ProgramFlow{ID: v.ID, Test: isTestRecipe(v.ID, v.ID), Schedule: b.Spec.Schedule, Holdout: b.Spec.Holdout, Runs: convertProgramRuns(runs)})
	}
	return out, nil
}

func convertProgramRuns(runs []store.Run) []pipeline.ProgramRun {
	out := make([]pipeline.ProgramRun, 0, len(runs))
	for i := range runs {
		r := &runs[i]
		out = append(out, pipeline.ProgramRun{ID: r.RunID, Mode: r.Mode, Status: r.Status, ErrorCode: r.ErrorCode, ErrorMessage: r.ErrorMessage,
			Started: r.StartedAt, Approved: r.ApprovedAt, Finished: r.FinishedAt, CostUSD: r.CostUSD, HasCost: r.HasCost})
	}
	return out
}

type noLive struct{}

func (noLive) ReadSchedule(context.Context, string) (pipeline.TriggerState, error) {
	return pipeline.TriggerState{}, nil
}

func (noLive) ReadRule(context.Context, string) (pipeline.TriggerState, error) {
	return pipeline.TriggerState{}, nil
}

func (noLive) ReadStates(context.Context, string) ([]string, error) { return nil, nil }

func (noLive) ReadProgress(context.Context, string, string) (pipeline.Progress, error) {
	return pipeline.Progress{}, nil
}

func (noLive) ListExecutions(context.Context, string, string) ([]pipeline.Execution, error) {
	return nil, nil
}

func (noLive) ListJobRuns(context.Context, string, pipeline.JobMatch) ([]pipeline.JobRun, error) {
	return nil, nil
}

func (noLive) ExecutionARN(string, string) string { return "" }

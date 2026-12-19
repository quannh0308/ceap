package main

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"slices"

	"github.com/quannh0308/ceap/services/internal/understand/finders"
)

// The catch-up keeps this much of the stage's monthly data jobs limit free for people, and counts this much for one
// run of the machine: nyc_yellow, the largest dev family, costs 2.0 to 4.7 USD a run (spec 48 estimate).
const (
	ReserveUSD = 20
	RunUSD     = 5
)

// testData names the probes and fixtures the catch-up never runs, such as cube_taxi_probe.
var testData = regexp.MustCompile(`(?i)probe|fixture`)

// Event is what starts a catch-up pass: the daily rule, the deploy trigger, or the machine's last state, which names
// its own execution so the pass does not wait on it.
type Event struct {
	CatchUp string `json:"catchUp"`
	After   string `json:"after,omitempty"`
}

// Result says what one pass did: the version it started, or why it started none.
type Result struct {
	Started string   `json:"started,omitempty"`
	Stopped string   `json:"stopped,omitempty"`
	Waiting []string `json:"waiting,omitempty"`
}

// Deps are the reads and the one start the catch-up makes.
type Deps struct {
	Candidates func(ctx context.Context) ([]finders.Candidate, error)
	HasRuns    func(ctx context.Context, dataset string, version int, since string) (bool, error)
	Running    func(ctx context.Context, except string) (bool, error)
	Ingesting  func(ctx context.Context) (bool, error)
	BudgetLeft func(ctx context.Context) (float64, error)
	Start      func(ctx context.Context, c finders.Candidate) (string, error)
}

// Run starts the machine on the newest story version with a built cube and no model run yet, one version at a time.
// A version with no cube is left to the hourly understanding sweep, which builds it through the same code as
// POST /datasets/{id}/cube; its CubeReady then starts the machine.
func (d Deps) Run(ctx context.Context, e Event) (Result, error) {
	if why, err := d.busy(ctx, e.After); why != "" || err != nil {
		return Result{Stopped: why}, err
	}
	all, err := d.Candidates(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("list the story versions: %w", err)
	}
	slices.SortStableFunc(all, func(a, b finders.Candidate) int {
		return cmp.Or(b.Loaded.Compare(a.Loaded), cmp.Compare(a.Family, b.Family))
	})
	var res Result
	for _, c := range all {
		next, wait, err := d.consider(ctx, c)
		if err != nil {
			return res, err
		}
		if wait != "" {
			res.Waiting = append(res.Waiting, wait)
		}
		if next {
			res.Started, err = d.Start(ctx, c)
			if err == nil && res.Started == "" {
				res.Stopped = fmt.Sprintf("%s version %d: another pass already ran its model run on this cube", c.Dataset, c.Version)
			}
			slog.InfoContext(ctx, "catch-up started the model run", "dataset", c.Dataset, "version", c.Version, "execution", res.Started)
			return res, err
		}
	}
	res.Stopped = "every story version has its model run"
	return res, nil
}

// busy is why no run may start now: a user ingest, a model run in progress, or too little budget left.
func (d Deps) busy(ctx context.Context, self string) (string, error) {
	if on, err := d.Ingesting(ctx); err != nil || on {
		return "a data load is running; the catch-up waits for the next pass", err
	}
	if on, err := d.Running(ctx, self); err != nil || on {
		return "a model run is in progress; it starts the next version when it ends", err
	}
	left, err := d.BudgetLeft(ctx)
	if err != nil {
		return "", err
	}
	if left-RunUSD < ReserveUSD {
		return fmt.Sprintf("%.2f USD of the data jobs limit is left this month; the catch-up keeps %d USD free", left, ReserveUSD), nil
	}
	return "", nil
}

// consider is whether the candidate runs now, or what it waits for. Only a model run on the current cube counts, so
// a version whose cube was rebuilt, for example with a new grain, runs again.
func (d Deps) consider(ctx context.Context, c finders.Candidate) (next bool, wait string, err error) {
	if testData.MatchString(c.Dataset) {
		return false, "", nil
	}
	name := fmt.Sprintf("%s version %d", c.Dataset, c.Version)
	switch c.Cube {
	case finders.CubeBuilt:
	case finders.CubeNone:
		return false, name + ": no cube yet; the hourly sweep builds it", nil
	case finders.CubeBuilding:
		return false, name + ": its cube is being built", nil
	default:
		return false, name + ": its cube " + c.Cube + "; it waits for a new cube", nil
	}
	done, err := d.HasRuns(ctx, c.Dataset, c.Version, c.CubeAt)
	return !done, "", err
}

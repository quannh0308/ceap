package main

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const dpuPerWorker = 1

type glueStats struct {
	ExecutionTime float64 `json:"executionTime"`
	Workers       float64 `json:"workers"`
	DPUSeconds    float64 `json:"dpuSeconds"`
}

type chooseInput struct {
	RunID string    `json:"runId"`
	Mode  string    `json:"mode"`
	Step  string    `json:"step"`
	Glue  glueStats `json:"glue"`
}

type chooseOutput struct {
	RunID    string         `json:"runId"`
	Mode     string         `json:"mode"`
	Proposed map[string]int `json:"proposed"`
}

type runState interface {
	GetRun(ctx context.Context, runID string) (store.Run, error)
	UpdateRunStatus(ctx context.Context, runID, status string, p *chooser.Preview, errCode, errMsg string) error
}

type gapReader interface {
	ReadCounts(ctx context.Context, run chooser.RunRef) (chooser.Counts, int64, error)
	ReadEligibleGaps(ctx context.Context, run chooser.RunRef) ([]chooser.Gap, int64, error)
	ReadSample(ctx context.Context, run chooser.RunRef) ([]chooser.Gap, int64, error)
}

type proposalWriter interface {
	WriteProposals(ctx context.Context, run chooser.RunRef, props []chooser.Proposal, chosenAt time.Time) error
}

type publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type proposalFiles interface {
	WriteProposalFile(ctx context.Context, runID, kind string, props []chooser.Proposal) error
}

type autofillEstimator interface {
	chooser.Estimator
	Summarize(props []chooser.Proposal) *chooser.AutofillSummary
}

type enrichEstimator interface {
	chooser.Estimator
	Summarize(props []chooser.Proposal) *chooser.EnrichSummary
}

type chooseDeps struct {
	newEnrich   func(spec program.Spec) enrichEstimator
	runs        runState
	programs    program.Store
	gaps        gapReader
	writer      proposalWriter
	files       proposalFiles
	events      publisher
	newAutofill func() autofillEstimator
	fixAttempts fix.LatestReader
	executors   func(ctx context.Context, programID string) (chooser.ExecutorSet, error)
	now         func() time.Time
	candidates  candidate.Store
}

type actionsChosen struct {
	RunID          string         `json:"runId"`
	ProgramID      string         `json:"programId"`
	ProgramVersion int            `json:"programVersion"`
	Mode           string         `json:"mode"`
	RunDay         string         `json:"runDay"`
	Proposed       map[string]int `json:"proposed"`
	Treated        *int           `json:"treated,omitempty"`
	Holdout        *int           `json:"holdout,omitempty"`
}

func chooseActions(ctx context.Context, deps chooseDeps, in chooseInput) (chooseOutput, error) {
	run, spec, rows, err := loadRun(ctx, deps.runs, deps.programs, in)
	if err != nil {
		return chooseOutput{}, err
	}
	input, err := readGaps(ctx, deps.gaps, run)
	if err != nil {
		return chooseOutput{}, err
	}
	input.Spec, input.Counts.DatasetRows, input.Cost.GlueDPUSeconds = spec, rows, countDPUSeconds(in.Glue)
	enabled, err := deps.executors(ctx, run.ProgramID)
	if err != nil {
		return chooseOutput{}, err
	}
	fill, grounded, estimators := buildEstimators(deps, spec)
	held, err := proposeArms(ctx, deps, run, spec, &input, estimators, enabled)
	if err != nil {
		return chooseOutput{}, err
	}
	input.Autofill = fill.Summarize(input.Proposals)
	addEnrichSummary(&input, grounded)
	if err := writeProposals(ctx, deps, run, input.Proposals, held); err != nil {
		return chooseOutput{}, err
	}
	if err := publishGapsFound(ctx, deps.events, run, input.Counts); err != nil {
		return chooseOutput{}, err
	}
	preview := chooser.SummarizePreview(input)
	if err := deps.runs.UpdateRunStatus(ctx, run.RunID, store.StatusRunning, &preview, "", ""); err != nil {
		return chooseOutput{}, fmt.Errorf("store the preview of run %s: %w", run.RunID, err)
	}
	if err := recordCandidates(ctx, deps, run, spec, preview); err != nil {
		return chooseOutput{}, err
	}
	event := buildActionsChosen(run, preview.Proposed, len(input.Proposals), len(held))
	if err := deps.events.Publish(ctx, "ActionsChosen", event); err != nil {
		return chooseOutput{}, err
	}
	return chooseOutput{RunID: run.RunID, Mode: run.Mode, Proposed: preview.Proposed}, nil
}

func recordCandidates(ctx context.Context, deps chooseDeps, run chooser.RunRef, spec program.Spec, p chooser.Preview) error {
	if deps.candidates == nil {
		return nil
	}
	cands := candidate.FromPreview(spec, run.RunDay, p)
	if _, err := candidate.Record(ctx, deps.candidates, cands, deps.now().UTC().Format(time.RFC3339)); err != nil {
		return fmt.Errorf("record the candidates of run %s: %w", run.RunID, err)
	}
	return nil
}

func buildEstimators(deps chooseDeps, spec program.Spec) (autofillEstimator, enrichEstimator, map[string]chooser.Estimator) {
	fill := deps.newAutofill()
	estimators := map[string]chooser.Estimator{"auto_fill": fill}
	if deps.fixAttempts != nil {
		estimators[fix.Kind] = fix.AttemptEstimator{Attempts: deps.fixAttempts}
	}
	if deps.newEnrich == nil || !hasAction(spec, enrich.Kind) {
		return fill, nil, estimators
	}
	grounded := deps.newEnrich(spec)
	estimators[enrich.Kind] = grounded
	return fill, grounded, estimators
}

func addEnrichSummary(input *chooser.PreviewInput, grounded enrichEstimator) {
	if grounded == nil {
		return
	}
	input.Enrich = grounded.Summarize(input.Proposals)
	if input.Enrich != nil {
		input.Cost.ModelUSD = input.Enrich.SpentUSD
		input.Cost.PaidAPICalls += input.Enrich.Calls
	}
}

func proposeArms(ctx context.Context, deps chooseDeps, run chooser.RunRef, spec program.Spec, input *chooser.PreviewInput, est map[string]chooser.Estimator, enabled chooser.ExecutorSet) ([]chooser.Proposal, error) {
	if run.Mode != store.ModeLive {
		var err error
		input.Proposals, err = chooser.ProposeActions(ctx, run, spec, input.Eligible, est, enabled)
		return nil, err
	}
	treated, holdout := chooser.SplitArms(run.ProgramID, spec.Holdout, input.Eligible)
	pair, err := readLivePair(ctx, deps.candidates, run.ProgramID)
	if err != nil {
		return nil, err
	}
	champion, trial := treated, []chooser.Gap(nil)
	if pair.Challenger != "" {
		champion, trial = chooser.SplitChallenger(run.ProgramID, spec.Holdout, candidate.DefaultChallengerShare, treated)
	}
	if input.Proposals, err = chooser.ProposeActions(ctx, run, dropAction(spec, pair.Challenger), champion, est, enabled); err != nil {
		return nil, err
	}
	if len(trial) > 0 {
		tried, err := chooser.ProposeActions(ctx, run, dropAction(spec, pair.Champion), trial, est, enabled)
		if err != nil {
			return nil, err
		}
		input.Proposals = append(input.Proposals, chooser.MarkArm(tried, chooser.ArmChallenger)...)
	}
	return chooser.HoldOut(holdout), nil
}

func readLivePair(ctx context.Context, s candidate.Store, programID string) (candidate.LivePair, error) {
	if s == nil {
		return candidate.LivePair{}, nil
	}
	board, err := s.ReadBoard(ctx, programID)
	if err != nil {
		return candidate.LivePair{}, fmt.Errorf("read the candidates of %s: %w", programID, err)
	}
	pair, _ := board.FindLivePair(candidate.KindFillMethod)
	return pair, nil
}

func dropAction(spec program.Spec, id string) program.Spec {
	if id == "" {
		return spec
	}
	out := spec
	out.Actions = nil
	for i := range spec.Actions {
		if a := &spec.Actions[i]; a.Kind+":"+a.Method != id {
			out.Actions = append(out.Actions, *a)
		}
	}
	return out
}

func buildActionsChosen(run chooser.RunRef, proposed map[string]int, treated, holdout int) actionsChosen {
	e := actionsChosen{run.RunID, run.ProgramID, run.ProgramVersion, run.Mode, run.RunDay, proposed, nil, nil}
	if run.Mode == store.ModeLive {
		e.Treated, e.Holdout = &treated, &holdout
	}
	return e
}

type gapsFound struct {
	RunID       string         `json:"runId"`
	ProgramID   string         `json:"programId"`
	Mode        string         `json:"mode"`
	Gaps        int            `json:"gaps"`
	Subjects    int            `json:"subjects"`
	NotEligible map[string]int `json:"notEligible"`
}

func publishGapsFound(ctx context.Context, events publisher, run chooser.RunRef, c chooser.Counts) error {
	return events.Publish(ctx, "GapsFound", gapsFound{run.RunID, run.ProgramID, run.Mode, c.Gaps, c.Subjects, c.NotEligible})
}

func writeProposals(ctx context.Context, deps chooseDeps, run chooser.RunRef, props, held []chooser.Proposal) error {
	if run.Mode != store.ModeLive {
		return deps.writer.WriteProposals(ctx, run, props, deps.now())
	}
	byKind := map[string][]chooser.Proposal{}
	skipped := held
	for i := range props {
		p := &props[i]
		if !program.HasExecutor(p.Kind) {
			skipped = append(skipped, *p)
			continue
		}
		byKind[p.Kind] = append(byKind[p.Kind], *p)
	}
	for _, kind := range program.KindsWithExecutor() {
		if err := deps.files.WriteProposalFile(ctx, run.RunID, kind, byKind[kind]); err != nil {
			return err
		}
	}
	return deps.writer.WriteProposals(ctx, run, skipped, deps.now())
}

func loadRun(ctx context.Context, runs runState, programs program.Store, in chooseInput) (chooser.RunRef, program.Spec, int, error) {
	if in.Mode != store.ModeDryRun && in.Mode != store.ModeLive {
		return chooser.RunRef{}, program.Spec{}, 0, fmt.Errorf("run %s: mode %q is not supported", in.RunID, in.Mode)
	}
	r, err := runs.GetRun(ctx, in.RunID)
	if err != nil {
		return chooser.RunRef{}, program.Spec{}, 0, err
	}
	v, err := programs.GetProgramVersion(ctx, r.ProgramID, r.ProgramVersion)
	if err != nil {
		return chooser.RunRef{}, program.Spec{}, 0, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return chooser.RunRef{}, program.Spec{}, 0, fmt.Errorf("program %s version %d: %w", r.ProgramID, r.ProgramVersion, &program.ProblemsError{Problems: problems})
	}
	ref := chooser.RunRef{
		RunID: r.RunID, ProgramID: r.ProgramID, Mode: r.Mode, RunDay: r.RunDay, ProgramVersion: r.ProgramVersion,
		DatasetID: b.Spec.Dataset, SubjectColumn: b.Spec.Subject, DatasetVersion: r.DatasetVersion,
	}
	return ref, b.Spec, r.DatasetRows, nil
}

func readGaps(ctx context.Context, gaps gapReader, run chooser.RunRef) (chooser.PreviewInput, error) {
	var in chooser.PreviewInput
	counts, a, err := gaps.ReadCounts(ctx, run)
	if err != nil {
		return in, err
	}
	eligible, b, err := gaps.ReadEligibleGaps(ctx, run)
	if err != nil {
		return in, err
	}
	sample, c, err := gaps.ReadSample(ctx, run)
	if err != nil {
		return in, err
	}
	in.Counts, in.Eligible, in.Sample, in.Cost.AthenaBytes = counts, eligible, sample, a+b+c
	return in, nil
}

func countDPUSeconds(g glueStats) float64 {
	if g.DPUSeconds > 0 {
		return g.DPUSeconds
	}
	return g.ExecutionTime * g.Workers * dpuPerWorker
}

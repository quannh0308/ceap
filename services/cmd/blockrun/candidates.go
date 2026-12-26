package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	TaskFixtureTrain   = "fixture_train"
	TaskSageMakerTrain = "sagemaker_train"
	TaskSlotTake       = "slot_take"
	TaskSlotRelease    = "slot_release"
	TaskTransform      = "transform"
	TaskEmbed          = "embed"
	TaskJudge          = "judge_candidates"
	TaskAppSageMaker   = "app_sagemaker"
	TaskAppEndpoint    = "app_endpoint"
	judgeEntry         = "judge"
	appBoundaryEnv     = "CEAP_APP_BOUNDARY_ARN"
	appDataKeyEnv      = "CEAP_DATA_KEY_ARN"
	defaultMaxHours    = 1.0
	bytesPerValue      = 8
)

// Tasks are the Map tasks blockrun runs; a SageMaker fit itself is the state machine's own integration.
func Tasks() map[string]runner.TaskFunc {
	return map[string]runner.TaskFunc{
		TaskFixtureTrain: runFixtureTrain,
		TaskSlotTake:     takeSageMakerSlot,
		TaskSlotRelease:  releaseSageMakerSlot,
		TaskTransform:    runTransform,
		TaskEmbed:        runEmbed,
		TaskJudge:        runJudgeCandidates,
		TaskAppSageMaker: runAppSageMaker,
		TaskAppScores:    copyAppScores,
		TaskAppEndpoint:  runAppEndpoint,
	}
}

// fixtureTasks says whether this stage fits SageMaker candidates with the fixture task, a test stage setting only.
func fixtureTasks() bool { return os.Getenv("CEAP_FIXTURE_TASKS") == "on" }

func notBuilt(what string) error {
	return &runner.BlockPermanent{Words: what + " is not built yet in milestone 51"}
}

// ruleInputOf is what the backend rule reads of a train run: purpose, kinds, pins and the target's labelled rows.
func ruleInputOf(b *runner.BlockInput) mr.RuleInput {
	learner, backend := b.Recipe.Pins()
	in := mr.RuleInput{Purpose: b.Recipe.Purpose, Kinds: b.Recipe.InputKindsOf(), Learner: learner, Backend: backend, Binary: true}
	if b.Main != nil {
		in.Rows = b.Main.Counts.Out
		if n, known := labelClassesOf(b.Main.Data); known && n > binaryClasses {
			in.Binary = false
		}
		cols := 1
		if f, ok := b.Main.Data["columns"].([]any); ok {
			cols = max(len(f), 1)
		}
		for _, f := range b.Recipe.Features() {
			if f.InputKind != mr.InputTabular {
				cols += mr.EmbeddingDims
			}
		}
		in.Bytes = in.Rows * int64(cols) * bytesPerValue
	}
	return in
}

// trainCandidates is the train block's plan: none for today's Glue flow, else one Map item per candidate.
func trainCandidates(ctx context.Context, b *runner.BlockInput) (runner.Plan, error) {
	ref := b.Recipe.Block(mr.BlockTrain).App
	choice := pickTrainBackend(b, ref)
	switch choice.Rule {
	case mr.RuleRefused:
		return runner.Plan{}, permanent("%s", choice.Refused)
	case mr.RuleGlue:
		return runner.Plan{}, nil
	}
	hours := trainHours(b)
	plan := runner.Plan{}
	for _, c := range choice.Candidates {
		t, err := candidateTask(b, c, hours)
		if err != nil {
			return runner.Plan{}, err
		}
		plan.Candidates = append(plan.Candidates, t)
	}
	if ref != nil {
		t, err := trainAppCandidate(ctx, b, ref, hours)
		if err != nil {
			return runner.Plan{}, err
		}
		plan.Candidates = append(plan.Candidates, t)
		choice.Candidates = append(choice.Candidates, mr.Candidate{ID: t.ID, Learner: t.Learner, Backend: t.Backend})
	}
	if !fixtureTasks() && slices.ContainsFunc(plan.Candidates, func(c runner.CandidateTask) bool { return c.Backend == mr.BackendSageMaker }) {
		plan.Export, plan.ExportArgs = exportPlan(b)
		size, err := sizedExport(ctx, b, plan.Export)
		if err != nil {
			return runner.Plan{}, err
		}
		plan.ExportSize = size
	}
	raw, err := json.Marshal(choice)
	if err != nil {
		return runner.Plan{}, err
	}
	plan.JudgeArgs = map[string]string{"--entry": judgeEntry, "--backend": string(raw), "--family": b.Recipe.Family}
	return plan, nil
}

// pickTrainBackend is the backend rule's answer; a train block that names an app always gets CEAP's own SageMaker
// candidate beside the app, even where the rule alone would keep today's Glue flow.
func pickTrainBackend(b *runner.BlockInput, ref *mr.AppRef) mr.Choice {
	in := ruleInputOf(b)
	choice := mr.PickBackend(in)
	if ref != nil && choice.Rule == mr.RuleGlue {
		in.Backend = mr.BackendSageMaker
		choice = mr.PickBackend(in)
		choice.Why = "The train block names an app, so CEAP's own candidate trains on SageMaker beside it. " + choice.Why
	}
	return choice
}

func trainHours(b *runner.BlockInput) float64 {
	settings, _ := mr.Settings[mr.TrainSettings](b.Recipe.Block(mr.BlockTrain))
	if settings.MaxHours <= 0 {
		return defaultMaxHours
	}
	return settings.MaxHours
}

// trainAppCandidate is the train block's app as one more SageMaker candidate: its bundle must fill the train block with
// a sagemaker runtime, and the stage must hold the app boundary and data key that keep its job network-isolated in its
// own install's role.
func trainAppCandidate(ctx context.Context, b *runner.BlockInput, ref *mr.AppRef, hours float64) (runner.CandidateTask, error) {
	if os.Getenv(appBoundaryEnv) == "" || os.Getenv(appDataKeyEnv) == "" {
		return runner.CandidateTask{}, permanent("the train block names app %s, but this stage has no app boundary or data key, so its job cannot run isolated in its own role", ref.App)
	}
	_, ba, err := readBundle(ctx, b.Recipe, mr.BlockTrain, ref)
	if err != nil {
		return runner.CandidateTask{}, err
	}
	if ba.Runtime != app.RuntimeSageMaker || ba.SageMaker == nil {
		return runner.CandidateTask{}, permanent("the train block's app %s is a %s app; only a sagemaker app trains beside CEAP's own candidate", ref.App, ba.Runtime)
	}
	t := appCandidate(b, ba, ref, hours)
	t.Family = b.Recipe.Family
	return t, nil
}

func candidateTask(b *runner.BlockInput, c mr.Candidate, hours float64) (runner.CandidateTask, error) {
	t := runner.CandidateTask{ID: c.ID, Learner: c.Learner, Backend: c.Backend, GateKind: org.KindSageMaker, Minutes: int(hours * 60),
		Step: fmt.Sprintf("recipe train candidate %s", c.ID)}
	if fixtureTasks() {
		t.Task, t.USD = TaskFixtureTrain, fixtureUSD(hours)
		return t, nil
	}
	return sageMakerCandidate(b, c, t, hours)
}

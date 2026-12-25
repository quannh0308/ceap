package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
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
		if n, ok := b.Main.Data["classes"].(float64); ok && n > 2 {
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
func trainCandidates(_ context.Context, b *runner.BlockInput) (runner.Plan, error) {
	choice := mr.PickBackend(ruleInputOf(b))
	switch choice.Rule {
	case mr.RuleRefused:
		return runner.Plan{}, permanent("%s", choice.Refused)
	case mr.RuleGlue:
		return runner.Plan{}, nil
	}
	settings, _ := mr.Settings[mr.TrainSettings](b.Recipe.Block(mr.BlockTrain))
	hours := settings.MaxHours
	if hours <= 0 {
		hours = defaultMaxHours
	}
	plan := runner.Plan{}
	for _, c := range choice.Candidates {
		t, err := candidateTask(b, c, hours)
		if err != nil {
			return runner.Plan{}, err
		}
		plan.Candidates = append(plan.Candidates, t)
	}
	if !fixtureTasks() && slices.ContainsFunc(choice.Candidates, func(c mr.Candidate) bool { return c.Backend == mr.BackendSageMaker }) {
		plan.Export, plan.ExportArgs = exportPlan(b)
	}
	raw, err := json.Marshal(choice)
	if err != nil {
		return runner.Plan{}, err
	}
	plan.JudgeArgs = map[string]string{"--entry": judgeEntry, "--backend": string(raw), "--family": b.Recipe.Family}
	return plan, nil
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

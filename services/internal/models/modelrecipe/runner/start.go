package runner

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func (r *Runner) start(ctx context.Context, req Request) (Response, error) {
	in, err := r.fillInput(ctx, req.Input)
	if err != nil {
		return Response{}, err
	}
	rec, err := r.recipe(ctx, in)
	if err != nil {
		return Response{}, &RunRefused{Words: fmt.Sprintf("recipe version %d cannot be read: %s", in.RecipeVersion, CauseWords(err)), Cause: err.Error()}
	}
	live, err := r.Store.GetLive(ctx, in.RecipeID)
	if err != nil && !errors.Is(err, mr.ErrNotFound) {
		return Response{}, err
	}
	if err := r.refusal(ctx, in, rec, live); err != nil {
		return Response{}, err
	}
	if err := r.claimSlot(ctx, req.Execution, in); err != nil {
		return Response{}, err
	}
	if _, err := r.Store.StartRun(ctx, in, mr.Pointer{RecipeVersion: live.RecipeVersion, ModelVersion: live.Champion.Version}); err != nil && !errors.Is(err, mr.ErrExists) {
		return Response{}, err
	}
	if err := r.ensureAlarm(ctx, in.RecipeID); err != nil {
		return Response{}, err
	}
	blocks := blocksOf(in)
	carry, start, err := r.carryResumed(ctx, in, blocks)
	if err != nil {
		return Response{}, err
	}
	return Response{Input: in, Blocks: blocks, Start: start, Carry: carry, Unit: rec.Family}, nil
}

func (r *Runner) carryResumed(ctx context.Context, in mr.FlowInput, blocks []string) (carry map[string]string, start int, err error) {
	carry = map[string]string{}
	if in.Resume == nil {
		return carry, 0, nil
	}
	start = indexOf(blocks, in.Resume.Block)
	for _, b := range blocks[:start] {
		k := OutputKey(in.Resume.RunID, b)
		carry[b] = k
		if err := r.Store.SetBlock(ctx, in, b, mr.BlockState{State: KindCarried, OutputKey: k}); err != nil {
			return nil, 0, err
		}
	}
	return carry, start, nil
}

func (r *Runner) fillInput(ctx context.Context, in mr.FlowInput) (mr.FlowInput, error) {
	switch {
	case in.RecipeID == "" || in.RunID == "":
		return in, &RunRefused{Words: "a flow input names its recipe and run"}
	case !slices.Contains([]string{mr.FlowTrain, mr.FlowScore, mr.FlowExperiment}, in.Flow):
		return in, &RunRefused{Words: fmt.Sprintf("flow %q is not train, score or experiment", in.Flow)}
	case in.Mode == "":
		in.Mode = mr.ModeRun
	}
	if !slices.Contains(mr.Modes, in.Mode) {
		return in, &RunRefused{Words: fmt.Sprintf("mode %q is not run, practice, trial or single", in.Mode)}
	}
	if in.RunDay == "" {
		in.RunDay = r.Now().UTC().Format("2006-01-02")
	}
	if in.Trigger == "" {
		in.Trigger = mr.TriggerManual
	}
	if in.Trigger != mr.TriggerSchedule && in.RecipeVersion > 0 {
		return in, nil
	}
	live, err := r.Store.GetLive(ctx, in.RecipeID)
	if err != nil {
		return in, &RunRefused{Words: "the recipe has no live version to run on a schedule"}
	}
	in.RecipeVersion, in.ModelVersion = live.RecipeVersion, live.Champion.Version
	return in, nil
}

func (r *Runner) refusal(ctx context.Context, in mr.FlowInput, rec mr.Recipe, live mr.Live) error {
	if in.Trigger == mr.TriggerSchedule {
		fails, err := r.Store.GetFails(ctx, in.RecipeID, in.Flow)
		if err != nil {
			return err
		}
		if fails.Paused {
			return &RunRefused{Words: fmt.Sprintf("paused after %d failed runs", mr.FailsToPause)}
		}
	}
	if in.Flow == mr.FlowScore && in.RecipeVersion != live.RecipeVersion {
		return &RunRefused{Words: fmt.Sprintf("%s: version %d is not live", mr.ErrNotLive.Error(), in.RecipeVersion)}
	}
	contractOf := func(block string, v int) (string, error) {
		b, err := r.Store.GetBlock(ctx, in.RecipeID, block, v)
		return b.Contract, err
	}
	problems := mr.ChainCheck(rec, in.Flow, blocksOf(in), contractOf, func(s mr.SideInput) bool { return r.resolvable(ctx, rec, in, s) })
	if in.Flow == mr.FlowTrain {
		problems = append(problems, mr.PinProblems(rec, r.Store.Currents(ctx))...)
	}
	problems = append(problems, mr.ShapeProblems(rec)...)
	if len(problems) == 0 {
		return nil
	}
	words := make([]string, len(problems))
	for i, p := range problems {
		words[i] = p.String()
	}
	refused := &RunRefused{Words: "the chain check refused the run before any spend: " + strings.Join(words, "; ")}
	return errors.Join(refused, r.recordRefusal(ctx, in, "refused: "+refused.Words))
}

func (r *Runner) recordRefusal(ctx context.Context, in mr.FlowInput, words string) error {
	if _, err := r.Store.StartRun(ctx, in, mr.Pointer{}); err != nil && !errors.Is(err, mr.ErrExists) {
		return err
	}
	if err := r.Store.FinishRun(ctx, in, mr.RunFailed, words); err != nil {
		return err
	}
	return r.countFailure(ctx, in)
}

func (r *Runner) resolvable(ctx context.Context, rec mr.Recipe, in mr.FlowInput, s mr.SideInput) bool {
	switch s.From {
	case mr.FromStore:
		if s.Contract != "pairs/1" {
			return true
		}
		_, err := r.Store.GetPairs(ctx, in.RecipeID, in.RecipeVersion)
		return err == nil
	case mr.FromLive:
		_, err := r.Store.GetLive(ctx, in.RecipeID)
		return err == nil || in.Flow != mr.FlowScore
	}
	return rec.RecipeID != ""
}

// Executions reads recipe flow executions: whether one is still running, and the input an ended one started with.
type Executions interface {
	Running(ctx context.Context, flow, execution string) (bool, error)
	Input(ctx context.Context, executionArn string) (mr.FlowInput, error)
}

// stopWords are the state and plain reason of a run whose flow ended without its own Finish.
var stopWords = map[string][2]string{
	"ABORTED":   {mr.RunStopped, "This run was stopped before it finished. The blocks after the last one shown did not run."},
	"TIMED_OUT": {mr.RunStopped, "This run passed the time limit of a recipe flow and was stopped. The blocks after the last one shown did not run."},
	"FAILED":    {mr.RunFailed, "This run's flow failed outside its blocks and recorded no reason. The stage's logs have the details."},
}

// release runs when a flow's execution ends, however it ends: it frees the flow slot and every SageMaker lease the
// run's candidates hold, and a run whose flow ended without its own Finish reads as stopped or failed, in words.
func (r *Runner) release(ctx context.Context, req Request) error {
	if err := r.Store.ReleaseSlot(ctx, req.Execution); err != nil {
		return err
	}
	if err := r.Store.ReleaseRunSageMakerSlots(ctx, req.Execution); err != nil {
		return err
	}
	words, ended := stopWords[req.End]
	if !ended || r.Running == nil || req.ExecutionArn == "" {
		return nil
	}
	in, err := r.Running.Input(ctx, req.ExecutionArn)
	if err != nil {
		return err
	}
	return r.Store.StopRun(ctx, in, words[0], ownWords(words[1]))
}

// claimSlot takes a flow slot; when all are held, it first frees every slot whose holder execution is no longer
// running (one that timed out, was aborted or ended without releasing), then tries once more.
func (r *Runner) claimSlot(ctx context.Context, execution string, in mr.FlowInput) error {
	_, err := r.Store.ClaimSlot(ctx, execution, in.RecipeID, in.Flow)
	if !errors.Is(err, mr.ErrNoSlot) {
		return err
	}
	if r.Running == nil {
		return &SlotsBusy{}
	}
	held, err := r.Store.HeldSlots(ctx)
	if err != nil {
		return err
	}
	for _, h := range held {
		live, err := r.Running.Running(ctx, h.Flow, h.Holder)
		if err != nil {
			return fmt.Errorf("read the slot %d holder %s: %w", h.N, h.Holder, err)
		}
		if !live {
			if err := r.Store.ReclaimSlot(ctx, h.N, h.Holder); err != nil {
				return err
			}
		}
	}
	if _, err := r.Store.ClaimSlot(ctx, execution, in.RecipeID, in.Flow); errors.Is(err, mr.ErrNoSlot) {
		return &SlotsBusy{}
	} else if err != nil {
		return err
	}
	return nil
}

package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type fakeExecutions struct {
	stopped map[string]bool
	err     error
	inputs  map[string]mr.FlowInput
}

func (f fakeExecutions) Input(_ context.Context, arn string) (mr.FlowInput, error) {
	return f.inputs[arn], f.err
}

func (f fakeExecutions) Running(_ context.Context, _, execution string) (bool, error) {
	return !f.stopped[execution], f.err
}

func TestEveryWayAFlowEndsFreesItsSlot(t *testing.T) {
	rec := loadFixture(t, "retail-repeat-buyers")
	for _, end := range []string{"SUCCEEDED", "FAILED", "TIMED_OUT", "ABORTED"} {
		t.Run(end, func(t *testing.T) {
			g := newRig(t)
			ctx := context.Background()
			g.live(t, rec)
			endFlow(t, g, scoreInput(rec, "r-"+end), end)
			if held, _ := g.store.Slots(ctx); len(held) != 0 {
				t.Fatalf("a flow that ended %s still holds %v", end, held)
			}
		})
	}
}

func TestASlotWhoseHolderStoppedIsTakenAtOnce(t *testing.T) {
	rec := loadFixture(t, "nyc-yellow-busy-zone-hours")
	g := newRig(t)
	ctx := context.Background()
	g.live(t, rec)
	for i := 1; i <= mr.FlowSlots; i++ {
		if _, err := g.store.ClaimSlot(ctx, fmt.Sprintf("busy-%d", i), "x", mr.FlowTrain); err != nil {
			t.Fatal(err)
		}
	}
	start := Request{Op: OpStart, Input: scoreInput(rec, "r-next"), Execution: "exec-next"}
	g.r.Running = fakeExecutions{}
	if _, err := g.r.Handle(ctx, start); !errors.As(err, new(*SlotsBusy)) {
		t.Fatalf("a fifth flow started while four run: %v", err)
	}
	g.r.Running = fakeExecutions{stopped: map[string]bool{"busy-3": true}, err: errors.New("throttled")}
	if _, err := g.r.Handle(ctx, start); err == nil || errors.As(err, new(*SlotsBusy)) {
		t.Fatalf("a holder that cannot be read must not be freed: %v", err)
	}
	if held, _ := g.store.Slots(ctx); held[3] != "busy-3" {
		t.Fatalf("slot 3 was freed on a failed read: %v", held)
	}
	g.r.Running = fakeExecutions{stopped: map[string]bool{"busy-3": true}}
	if _, err := g.r.Handle(ctx, start); err != nil {
		t.Fatalf("the aborted holder's slot was not taken: %v", err)
	}
	if held, _ := g.store.Slots(ctx); held[3] != "exec-next" || len(held) != mr.FlowSlots {
		t.Fatalf("%v", held)
	}
}

// endFlow ends one flow the way Step Functions would: a passed or failed flow through its own Finish state, a timed
// out or aborted one with no state at all, so only the release the end event sends frees its slot.
func endFlow(t *testing.T, g *rig, in mr.FlowInput, end string) {
	t.Helper()
	ctx := context.Background()
	switch end {
	case "SUCCEEDED":
		in.Mode = mr.ModePractice
		if res := g.drive(t, in, "exec-1"); res.state != mr.RunPassed {
			t.Fatalf("%+v", res)
		}
		return
	case "FAILED":
		in.Stub = &mr.StubPlan{TransientFails: map[string]int{mr.BlockScore: 9}}
		if res := g.drive(t, in, "exec-1"); res.state != mr.RunFailed {
			t.Fatalf("%+v", res)
		}
		return
	}
	if _, err := g.r.Handle(ctx, Request{Op: OpStart, Input: in, Execution: "exec-1"}); err != nil {
		t.Fatal(err)
	}
	if held, _ := g.store.Slots(ctx); held[1] != "exec-1" {
		t.Fatalf("the started flow holds no slot: %v", held)
	}
	if _, err := g.r.Handle(ctx, Request{Op: OpRelease, Execution: "exec-1"}); err != nil {
		t.Fatal(err)
	}
}

func TestAFlowThatEndsWithoutItsFinishReadsStoppedOrFailedInWordsAndFreesItsSageMakerLeases(t *testing.T) {
	rec := loadFixture(t, "retail-repeat-buyers")
	for _, c := range []struct{ end, state string }{
		{"ABORTED", mr.RunStopped}, {"TIMED_OUT", mr.RunStopped}, {"FAILED", mr.RunFailed}, {"SUCCEEDED", mr.RunRunning},
	} {
		t.Run(c.end, func(t *testing.T) { endWithoutFinish(t, rec, c.end, c.state) })
	}
}

func TestAFinishedRunKeepsWhatItSaidWhenItsEndArrives(t *testing.T) {
	rec := loadFixture(t, "retail-repeat-buyers")
	g := newRig(t)
	ctx := context.Background()
	g.live(t, rec)
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RunID: "r-done", Trigger: mr.TriggerSchedule}
	if res := g.drive(t, in, in.RunID); res.state != mr.RunPassed {
		t.Fatalf("%+v", res)
	}
	got, _ := g.store.GetRun(ctx, rec.RecipeID, mr.FlowTrain, in.RunID)
	g.r.Running = fakeExecutions{inputs: map[string]mr.FlowInput{"arn": got.Input}}
	if _, err := g.r.Handle(ctx, Request{Op: OpRelease, Execution: in.RunID, ExecutionArn: "arn", End: "ABORTED"}); err != nil {
		t.Fatal(err)
	}
	if run, _ := g.store.GetRun(ctx, rec.RecipeID, mr.FlowTrain, in.RunID); run.State != mr.RunPassed {
		t.Fatalf("a passed run was overwritten: %q", run.State)
	}
}

// endWithoutFinish starts a train run that holds a SageMaker lease, ends its flow with the given status the way the
// end rule reports it, and checks the run's record and the leases left.
func endWithoutFinish(t *testing.T, rec mr.Recipe, end, state string) {
	t.Helper()
	g := newRig(t)
	ctx := context.Background()
	g.live(t, rec)
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RunID: "r-" + end, Trigger: mr.TriggerManual}
	start, err := g.r.Handle(ctx, Request{Op: OpStart, Input: in, Execution: in.RunID})
	if err != nil {
		t.Fatal(err)
	}
	arn := "arn:aws:states:r:1:execution:ceap-dev-recipe-train:" + in.RunID
	g.r.Running = fakeExecutions{inputs: map[string]mr.FlowInput{arn: start.Input}}
	lease := mr.SageMakerSlot{Pool: "ml.m5.xlarge:spot", N: 1, Holder: in.RunID + "/app", Until: time.Now().Add(time.Hour)}
	other := mr.SageMakerSlot{Pool: "ml.m5.xlarge:spot", N: 2, Holder: "r-other/app", Until: time.Now().Add(time.Hour)}
	for _, l := range []mr.SageMakerSlot{lease, other} {
		if err := g.store.TakeSageMakerSlot(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	if err := g.store.NoteSageMakerPool(ctx, lease.Pool); err != nil {
		t.Fatal(err)
	}
	if _, err := g.r.Handle(ctx, Request{Op: OpRelease, Execution: in.RunID, ExecutionArn: arn, End: end}); err != nil {
		t.Fatal(err)
	}
	run, err := g.store.GetRun(ctx, rec.RecipeID, mr.FlowTrain, in.RunID)
	if err != nil || run.State != state {
		t.Fatalf("a flow that ended %s reads %q, want %q (%v)", end, run.State, state, err)
	}
	if state != mr.RunRunning && (run.Error == "" || run.EndedAt == nil) {
		t.Fatalf("a %s run needs its reason and end: %+v", state, run)
	}
	left, _ := g.store.SageMakerSlots(ctx, lease.Pool)
	if len(left) != 1 || left[0].Holder != other.Holder {
		t.Fatalf("the run's lease must go and another run's stay: %+v", left)
	}
}

package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type fakeExecutions struct {
	stopped map[string]bool
	err     error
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

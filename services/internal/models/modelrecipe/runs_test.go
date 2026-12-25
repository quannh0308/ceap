package modelrecipe

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestFourSlotsAndAFifthWaits(t *testing.T) {
	st, _, _ := newTestStore()
	ctx := context.Background()
	for i := 1; i <= FlowSlots; i++ {
		n, err := st.ClaimSlot(ctx, fmt.Sprintf("exec-%d", i), "r", FlowTrain)
		if err != nil || n != i {
			t.Fatalf("slot %d: %d %v", i, n, err)
		}
	}
	if _, err := st.ClaimSlot(ctx, "exec-5", "r", FlowTrain); !errors.Is(err, ErrNoSlot) {
		t.Fatalf("a fifth flow got a slot: %v", err)
	}
	if n, err := st.ClaimSlot(ctx, "exec-2", "r", FlowTrain); err != nil || n != 2 {
		t.Fatalf("a holder claims its own slot again: %d %v", n, err)
	}
	if err := st.ReleaseSlot(ctx, "exec-2"); err != nil {
		t.Fatal(err)
	}
	if n, err := st.ClaimSlot(ctx, "exec-5", "r", FlowTrain); err != nil || n != 2 {
		t.Fatalf("the freed slot: %d %v", n, err)
	}
	held, err := st.Slots(ctx)
	if err != nil || len(held) != 4 || held[2] != "exec-5" {
		t.Fatalf("%v %v", held, err)
	}
}

func TestParkResumeExpireAndAMovedPointer(t *testing.T) {
	st, _, _ := newTestStore()
	ctx := context.Background()
	r := Recipe{Schema: 1, RecipeID: "parked", Family: "f"}
	seed(t, st, r, 1, 2)
	if _, err := st.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAccept, To: Pointer{1, 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	in := FlowInput{RecipeID: r.RecipeID, Flow: FlowScore, RecipeVersion: 1, ModelVersion: 1, RunID: "run-1", Mode: ModeRun, Trigger: TriggerSchedule}
	if _, err := st.StartRun(ctx, in, Pointer{1, 1}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetBlock(ctx, in, BlockScore, BlockState{State: RunPassed, OutputKey: "executions/run-1/score/output.json"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResumeInput(ctx, r.RecipeID, FlowScore, "run-1", "run-2"); !errors.Is(err, ErrNotParked) {
		t.Fatalf("a running run resumed: %v", err)
	}
	if _, err := st.ParkRun(ctx, in, BlockSend); err != nil {
		t.Fatal(err)
	}
	got, err := st.ResumeInput(ctx, r.RecipeID, FlowScore, "run-1", "run-2")
	if err != nil || got.Resume.Block != BlockSend || got.Resume.RunID != "run-1" || got.RunID != "run-2" || got.ModelVersion != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := st.ResumeInput(ctx, r.RecipeID, FlowScore, "run-1", "run-2b"); !errors.Is(err, ErrNotParked) {
		t.Fatalf("a run resumed twice: %v", err)
	}
	if _, err := st.ParkRun(ctx, in, BlockSend); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Move(ctx, MoveRequest{RecipeID: r.RecipeID, Kind: MoveAutoPromote, To: Pointer{1, 2}, By: "rule"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.ResumeInput(ctx, r.RecipeID, FlowScore, "run-1", "run-3"); !errors.Is(err, ErrPointer) {
		t.Fatalf("a resume after a move: %v", err)
	}
	checkExpiry(t, st, r)
}

func checkExpiry(t *testing.T, st *Store, r Recipe) {
	ctx := context.Background()
	st.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if _, err := st.ResumeInput(ctx, r.RecipeID, FlowScore, "run-1", "run-4"); !errors.Is(err, ErrExpired) {
		t.Fatalf("an expired wait: %v", err)
	}
	run, _ := st.GetRun(ctx, r.RecipeID, FlowScore, "run-1")
	if run.State != RunExpired {
		t.Fatalf("state %s", run.State)
	}
	runs, err := st.Runs(ctx, r.RecipeID, 10)
	if err != nil || len(runs) != 1 {
		t.Fatalf("%d runs %v", len(runs), err)
	}
}

func TestThreeFailuresPause(t *testing.T) {
	st, _, _ := newTestStore()
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		f, err := st.CountFailure(ctx, "r", FlowScore)
		if err != nil || f.Count != i || f.Paused != (i == 3) {
			t.Fatalf("failure %d: %+v %v", i, f, err)
		}
	}
	if err := st.ClearFailures(ctx, "r", FlowScore); err != nil {
		t.Fatal(err)
	}
	if f, _ := st.GetFails(ctx, "r", FlowScore); f.Count != 0 || f.Paused {
		t.Fatalf("%+v", f)
	}
}

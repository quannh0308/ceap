package runner

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestAGlueStepDeniedS3ReadsWhichDataItCouldNotRead(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "loans-late", Family: "bank", Table: "accounts", Purpose: mr.PurposeClassify,
		Blocks: map[string]mr.Block{mr.BlockTarget: {Source: mr.SourceDefault, Version: 1, Settings: json.RawMessage(`{"label":"column","table":"loans","version":1,"condition":"late = 1"}`)}}}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-1", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{mr.BlockData, mr.BlockFeatures} {
		if err := g.store.SetBlock(ctx, in, b, mr.BlockState{State: mr.RunPassed}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(map[string]string{"Error": "Glue.AWSGlueException", "Cause": "An error occurred while calling o323.createOrReplace. Access Denied (Service: S3, Status Code: 403, Request ID: R1)"})
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: raw}); err != nil {
		t.Fatal(err)
	}
	run, err := g.store.GetRun(ctx, rec.RecipeID, mr.FlowTrain, "r-1")
	want := "CEAP could not read loans version 1, which the target step reads: access to it was denied. This is an access problem"
	if err != nil || !strings.HasPrefix(run.Error, want) || strings.Contains(run.Error, "o323") {
		t.Fatalf("%q %v", run.Error, err)
	}
}

func TestARawErrorOfAStepReadsInWordsAndNamesTheStep(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "subs-leave", Family: "telco", Table: "subs", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-2", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	for _, b := range []string{mr.BlockData, mr.BlockFeatures} {
		if err := g.store.SetBlock(ctx, in, b, mr.BlockState{State: mr.RunPassed}); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(map[string]string{"Error": "Glue.AWSGlueException", "Cause": "IndexError: list index out of range"})
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: raw}); err != nil {
		t.Fatal(err)
	}
	run, err := g.store.GetRun(ctx, rec.RecipeID, mr.FlowTrain, "r-2")
	if err != nil || !strings.HasPrefix(run.Error, "A step stopped on an error CEAP did not expect while it marked the target") || strings.Contains(run.Error, "index") {
		t.Fatalf("%q %v", run.Error, err)
	}
}

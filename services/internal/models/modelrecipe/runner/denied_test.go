package runner

import (
	"context"
	"encoding/json"
	"regexp"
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
	want := ownedMark + "CEAP could not read loans version 1, which the target step reads: access to it was denied. This is an access problem"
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
	if err != nil || !strings.HasPrefix(run.Error, ownedMark+"A step stopped on an error CEAP did not expect while it marked the target") || strings.Contains(run.Error, "index") {
		t.Fatalf("%q %v", run.Error, err)
	}
}

// TestEveryWordedBlockErrorIsScrubbedWhereItIsWorded: a worded error that wraps a read, a decoder or an SDK error, from
// collect or any other path, reads with no S3 key, decoder text, ARN or request id, because BlockPermanent words it.
func TestEveryWordedBlockErrorIsScrubbedWhereItIsWorded(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	in := mr.FlowInput{RecipeID: "subs-leave", RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-3", Trigger: mr.TriggerManual}
	_, err := g.r.Handle(ctx, Request{Op: OpCollect, Input: in, Block: mr.BlockTarget})
	raw := regexp.MustCompile(`executions/|output\.json|arn:aws|\d{12}|RequestID|invalid character|unexpected end of JSON|NoSuchKey|[A-Z][A-Za-z0-9]*Error\b`)
	if err == nil || raw.MatchString(err.Error()) || !strings.HasPrefix(err.Error(), "permanent: the block job wrote no output") {
		t.Fatalf("collect of a missing output reads %v", err)
	}
	var bad any
	decode := json.Unmarshal([]byte(`{"a":1},`), &bad)
	for _, words := range []string{
		"the main input is not JSON: " + decode.Error(),
		"the main input is not JSON: unexpected end of JSON input",
		"the lake query failed: operation error Athena: StartQueryExecution, https response error StatusCode: 400, RequestID: 1f, InvalidRequestException: line 1:8: mismatched input",
		"read athena/0003a26a-4c7a.csv: AccessDenied: User: arn:aws:sts::592791080864:assumed-role/x",
	} {
		if got := (&BlockPermanent{Words: words}).Error(); raw.MatchString(got) {
			t.Errorf("%q reads %q", words, got)
		}
	}
}

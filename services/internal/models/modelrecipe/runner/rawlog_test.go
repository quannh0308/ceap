package runner

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// TestEveryScrubbedBlockErrorIsLoggedRawFirst: each path whose error the owner reads scrubbed or reworded writes the
// full raw text to the stage's log once, with the run and block, so "the stage's logs have the details" holds.
func TestEveryScrubbedBlockErrorIsLoggedRawFirst(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	in := mr.FlowInput{RecipeID: "subs-leave", RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-raw", Trigger: mr.TriggerManual}
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "subs-leave", Family: "telco", Table: "subs", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	g.objects.Objects = map[string]string{"executions/r-raw/data/output.json": `{"a":1},`}
	cases := []struct {
		name string
		req  Request
		raw  []string
	}{
		{"collect of a missing output", Request{Op: OpCollect, Input: in, Block: mr.BlockTarget}, []string{"executions/r-raw/target/output.json", "NoSuchKey"}},
		{"main input not JSON", Request{Op: OpRun, Input: in, Block: mr.BlockFeatures, Carry: map[string]string{mr.BlockData: "executions/r-raw/data/output.json"}},
			[]string{"invalid character ','"}},
	}
	for _, c := range cases {
		buf := captureLog(t)
		_, err := g.r.Handle(ctx, c.req)
		var p *BlockPermanent
		if !errors.As(err, &p) || strings.Contains(err.Error(), c.raw[0]) {
			t.Fatalf("%s: the owner's words %v", c.name, err)
		}
		logged := buf.String()
		for _, want := range append(c.raw, `"run":"r-raw"`, `"block":"`+c.req.Block+`"`) {
			if !strings.Contains(logged, want) {
				t.Errorf("%s: the log lacks %q: %s", c.name, want, logged)
			}
		}
		if n := strings.Count(logged, "recipe block failed"); n != 1 {
			t.Errorf("%s: the raw text was logged %d times", c.name, n)
		}
	}
	checkClassifyAndCleanWords(t, in)
}

func checkClassifyAndCleanWords(t *testing.T, in mr.FlowInput) {
	t.Helper()
	ctx := context.Background()
	buf := captureLog(t)
	logRaw(ctx, Request{Op: OpRun, Input: in, Block: mr.BlockTrain}, classify(errors.New("panic: nil map write in zq8")))
	if !strings.Contains(buf.String(), "panic: nil map write in zq8") {
		t.Errorf("an unexpected raw error was not logged: %s", buf.String())
	}
	buf = captureLog(t)
	logRaw(ctx, Request{Op: OpRun, Input: in}, &BlockPermanent{Words: "the send block has no output of arm to read"})
	if buf.Len() != 0 || plain.Scrub("the send block has no output of arm to read") != "the send block has no output of arm to read" {
		t.Errorf("CEAP's own clean words were logged as raw: %s", buf.String())
	}
}

// TestARunFailureTheOwnerReadsInWordsIsLoggedRawWithItsBlock covers the finish path: a Step Functions cause the owner
// reads reworded is written raw to the log with the run and the block that stopped.
func TestARunFailureTheOwnerReadsInWordsIsLoggedRawWithItsBlock(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "subs-fin", Family: "telco", Table: "subs", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-fin", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.SetBlock(ctx, in, mr.BlockData, mr.BlockState{State: mr.RunPassed}); err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	raw := `{"Error":"States.TaskFailed","Cause":"IndexError: list index out of range at /tmp/glue-1/job.py"}`
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: []byte(raw)}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"IndexError: list index out of range at /tmp/glue-1/job.py", `"run":"r-fin"`, `"block":"features"`} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("the log lacks %q: %s", want, buf.String())
		}
	}
}

// TestCleanWordsAtFinishAreNotLoggedAsRaw: a failure already in CEAP's clean words (the block op logged its raw text)
// gives no "raw error" line at finish, so each failure has one raw line and no line is mislabelled.
func TestCleanWordsAtFinishAreNotLoggedAsRaw(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "subs-clean", Family: "telco", Table: "subs", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-clean", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	cause := `{"Error":"BlockPermanent","Cause":"{\"errorMessage\":\"permanent: the main input is not JSON: it is not valid JSON\",\"errorType\":\"BlockPermanent\"}"}`
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: []byte(cause)}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "raw error") {
		t.Fatalf("clean words were logged as a raw error: %s", buf.String())
	}
}

func TestTheFinishLogLineHoldsTheWholeCause(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := mr.Recipe{Schema: mr.Schema, RecipeID: "subs-cause", Family: "telco", Table: "subs", Purpose: mr.PurposeClassify}
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, RecipeVersion: 1, Flow: mr.FlowTrain, Mode: mr.ModeRun, RunID: "r-cause", Trigger: mr.TriggerManual}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	buf := captureLog(t)
	cause := `{"Error":"Glue.JobRunFailed","Cause":"{\"AllocatedCapacity\":2,\"ErrorMessage\":\"Command failed with exit code 1\",\"Id\":\"jr_cause\"}"}`
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: in, Execution: "x", State: mr.RunFailed, Error: []byte(cause)}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "AllocatedCapacity") || !strings.Contains(buf.String(), "jr_cause") {
		t.Fatalf("the log lost the whole cause: %s", buf.String())
	}
}

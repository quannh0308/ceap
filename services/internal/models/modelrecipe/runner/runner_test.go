package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
)

type rig struct {
	r       *Runner
	store   *mr.Store
	objects *recipetest.S3
	metrics *recipetest.Metrics
	gates   int
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db, objects, metrics := recipetest.NewDB(), &recipetest.S3{}, &recipetest.Metrics{}
	store := mr.NewStore(db, objects, "state", "artifacts")
	secrets := mr.NewArmSecrets(&recipetest.Secrets{Values: map[string]string{}}, "dev")
	r := New(Deps{Store: store, Objects: objects, Bucket: "artifacts", Secrets: secrets, Metrics: metrics, Stage: "dev", Handlers: StubHandlers()})
	return &rig{r: r, store: store, objects: objects, metrics: metrics}
}

func loadFixture(t *testing.T, name string) mr.Recipe {
	t.Helper()
	raw, err := os.ReadFile("../testdata/recipes/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (g *rig) live(t *testing.T, rec mr.Recipe) {
	t.Helper()
	ctx := context.Background()
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutModel(ctx, rec.RecipeID, mr.Model{Version: 1, RecipeVersion: 1, Ref: rec.RecipeID, Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: rec.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutPairs(ctx, rec.RecipeID, 1, []mr.Pair{{Treated: "161", Held: "237"}}); err != nil && !errors.Is(err, mr.ErrExists) {
		t.Fatal(err)
	}
}

type result struct {
	state   string
	refused error
	carry   map[string]string
}

func (g *rig) drive(t *testing.T, in mr.FlowInput, exec string) result {
	t.Helper()
	ctx := context.Background()
	start, err := g.r.Handle(ctx, Request{Op: OpStart, Input: in, Execution: exec})
	if err != nil {
		return result{state: "refused", refused: AsLambdaError(err)}
	}
	carry := start.Carry
	for _, block := range start.Blocks[start.Start:] {
		res, err := g.step(ctx, start.Input, block, carry, exec)
		if err != nil {
			raw, _ := json.Marshal(map[string]string{"Error": "BlockPermanent", "Cause": err.Error()})
			if _, ferr := g.r.Handle(ctx, Request{Op: OpFinish, Input: start.Input, Execution: exec, State: mr.RunFailed, Error: raw}); ferr != nil {
				t.Fatal(ferr)
			}
			return result{state: mr.RunFailed, refused: err, carry: carry}
		}
		carry = res.Carry
		if res.Waiting != "" {
			if _, err := g.r.Handle(ctx, Request{Op: OpPark, Input: start.Input, Block: block, Execution: exec, State: res.Waiting, Carry: carry}); err != nil {
				t.Fatal(err)
			}
			return result{state: "parked", carry: carry}
		}
	}
	if _, err := g.r.Handle(ctx, Request{Op: OpFinish, Input: start.Input, Execution: exec, State: mr.RunPassed, Carry: carry}); err != nil {
		t.Fatal(err)
	}
	return result{state: mr.RunPassed, carry: carry}
}

func (g *rig) step(ctx context.Context, in mr.FlowInput, block string, carry map[string]string, exec string) (Response, error) {
	prep, err := g.r.Handle(ctx, Request{Op: OpPrepare, Input: in, Block: block, Carry: carry, Execution: exec})
	if err != nil || prep.Kind == KindCarried {
		return prep, err
	}
	if prep.Gate != nil {
		g.gates++
	}
	var last error
	for retry := 0; retry <= 3; retry++ {
		res, err := g.r.Handle(ctx, Request{Op: OpRun, Input: in, Block: block, Carry: carry, RetryCount: retry, Execution: exec})
		var tr *BlockTransient
		if !errors.As(err, &tr) {
			return res, err
		}
		last = err
	}
	return Response{}, last
}

func scoreInput(rec mr.Recipe, run string) mr.FlowInput {
	return mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowScore, RecipeVersion: 1, ModelVersion: 1, RunID: run, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
}

func TestAFixtureFlowRunsEndToEndWithStubBlocks(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	for _, flow := range []string{mr.FlowTrain, mr.FlowExperiment} {
		in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: flow, RunID: "r-" + flow, Trigger: mr.TriggerSchedule}
		if res := g.drive(t, in, "exec-"+flow); res.state != mr.RunPassed {
			t.Fatalf("%s: %+v", flow, res)
		}
	}
	in := scoreInput(rec, "r-score")
	in.Mode = mr.ModePractice
	res := g.drive(t, in, "exec-score")
	if res.state != mr.RunPassed || len(res.carry) != len(mr.Flows[mr.FlowScore]) {
		t.Fatalf("%+v", res)
	}
	for block, k := range res.carry {
		if err := mr.ValidateOutput(block, []byte(g.objects.Objects[k])); err != nil {
			t.Errorf("%s: %v", block, err)
		}
	}
	if !strings.Contains(g.objects.Objects[OutputKey("r-score", mr.BlockSend)], "Practice: nothing was sent") {
		t.Fatal("a practice send sent")
	}
	if g.metrics.Sum("Runs") != 18 || g.metrics.Sum("RowsIn") == 0 || g.metrics.Sum(MetricFlowRun) != 3 || len(g.metrics.Alarms) == 0 {
		t.Fatalf("metrics runs %v alarms %v", g.metrics.Sum("Runs"), g.metrics.Alarms)
	}
	if g.metrics.Sum("Rejected") != 6 {
		t.Fatalf("rejections by reason: %v", g.metrics.Sum("Rejected"))
	}
}

func TestAnUndeclaredReadFailsTheBlock(t *testing.T) {
	t.Setenv("AWS_LAMBDA_FUNCTION_NAME", "ceap-test-blockrun")
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	in := scoreInput(rec, "r-undeclared")
	in.Stub = &mr.StubPlan{UndeclaredRead: mr.BlockSelect}
	res := g.drive(t, in, "exec-1")
	var p *BlockPermanent
	if res.state != mr.RunFailed || !errors.As(res.refused, &p) || !strings.Contains(p.Words, "undeclared read") {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(g.objects.Objects[OutputKey("r-undeclared", mr.BlockSelect)], `"kind":"permanent"`) {
		t.Fatal("the failed block wrote no error output")
	}
	run, err := g.store.GetRun(context.Background(), rec.RecipeID, mr.FlowScore, "r-undeclared")
	if err != nil || run.Blocks[mr.BlockSelect].Ran == nil || run.Blocks[mr.BlockSelect].Ran.Resource != "ceap-test-blockrun" {
		t.Fatalf("a failed block's record names what ran it: %v %+v", err, run.Blocks[mr.BlockSelect])
	}
	if g.metrics.Sum("Failures") != 1 || g.metrics.Sum(MetricFlowBad) != 1 {
		t.Fatalf("failures %v flow %v", g.metrics.Sum("Failures"), g.metrics.Sum(MetricFlowBad))
	}
}

func TestASwappedBlockThatDoesNotFitIsRefusedBeforeAnySpend(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	swapped := rec
	swapped.Blocks = map[string]mr.Block{}
	for k, v := range rec.Blocks {
		swapped.Blocks[k] = v
	}
	swapped.Blocks[mr.BlockSelect] = mr.Block{Source: mr.SourcePrompt, Version: 2}
	if err := g.store.PutVersion(ctx, swapped, mr.Version{Version: 2, MadeBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutBlock(ctx, rec.RecipeID, mr.BlockVersion{Block: mr.BlockSelect, Version: 2, Contract: "features/1"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RecipeVersion: 2, RunID: "r-swap"}
	if trainOK := g.drive(t, in, "exec-train"); trainOK.state != "parked" {
		t.Fatalf("the train flow has no select block and waits for Accept: %+v", trainOK)
	}
	if err := g.store.PutModel(ctx, rec.RecipeID, mr.Model{Version: 2, RecipeVersion: 2, Ref: rec.RecipeID, Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: rec.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 2, ModelVersion: 2}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	before := g.gates
	res := g.drive(t, mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowScore, RecipeVersion: 2, RunID: "r-swap-score", Trigger: mr.TriggerSchedule}, "exec-score")
	var refused *RunRefused
	if !errors.As(res.refused, &refused) || !strings.Contains(refused.Words, "writes features/1, and the chain needs select/1") || g.gates != before {
		t.Fatalf("%+v gates %d -> %d", res, before, g.gates)
	}
	run, _ := g.store.GetRun(ctx, rec.RecipeID, mr.FlowScore, "r-swap-score")
	if run.State != mr.RunFailed || len(run.Blocks) != 0 {
		t.Fatalf("run %+v", run)
	}
	if f, _ := g.store.GetFails(ctx, rec.RecipeID, mr.FlowScore); f.Count != 1 {
		t.Fatalf("a scheduled refusal is a failure: %+v", f)
	}
}

func TestATransientStartRefusalRetriesAndPasses(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	in := scoreInput(rec, "r-retry")
	in.Mode = mr.ModePractice
	in.Stub = &mr.StubPlan{TransientFails: map[string]int{mr.BlockScore: 2}}
	if res := g.drive(t, in, "exec-1"); res.state != mr.RunPassed {
		t.Fatalf("%+v", res)
	}
	in.RunID, in.Stub = "r-retry-out", &mr.StubPlan{TransientFails: map[string]int{mr.BlockScore: 9}}
	if res := g.drive(t, in, "exec-2"); res.state != mr.RunFailed {
		t.Fatalf("%+v", res)
	}
}

func TestParkedRunsHoldNoSlotAndResumeAtSend(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := loadFixture(t, "nyc-yellow-busy-zone-hours")
	g.live(t, rec)
	for i := 1; i <= 4; i++ {
		if res := g.drive(t, scoreInput(rec, fmt.Sprintf("r-park-%d", i)), fmt.Sprintf("exec-%d", i)); res.state != "parked" {
			t.Fatalf("run %d: %+v", i, res)
		}
	}
	if slots, _ := g.store.Slots(ctx); len(slots) != 0 {
		t.Fatalf("parked runs hold %v", slots)
	}
	for i := 5; i <= 8; i++ {
		if _, err := g.store.ClaimSlot(ctx, fmt.Sprintf("busy-%d", i), "x", mr.FlowScore); err != nil {
			t.Fatal(err)
		}
	}
	if res := g.drive(t, scoreInput(rec, "r-fifth"), "exec-5"); !errors.As(res.refused, new(*SlotsBusy)) {
		t.Fatalf("a fifth flow ran while four run: %+v", res)
	}
	for i := 5; i <= 8; i++ {
		_ = g.store.ReleaseSlot(ctx, fmt.Sprintf("busy-%d", i))
	}
	g.checkResume(t, rec)
}

func (g *rig) checkResume(t *testing.T, rec mr.Recipe) {
	t.Helper()
	ctx := context.Background()
	scoreBefore := g.objects.Objects[OutputKey("r-park-1", mr.BlockScore)]
	if err := g.store.ApproveRun(ctx, rec.RecipeID, mr.FlowScore, "r-park-1", "owner"); err != nil {
		t.Fatal(err)
	}
	in, err := g.store.ResumeInput(ctx, rec.RecipeID, mr.FlowScore, "r-park-1", "r-park-1-resume")
	if err != nil {
		t.Fatal(err)
	}
	gates := g.gates
	res := g.drive(t, in, "exec-resume")
	if res.state != mr.RunPassed || g.gates != gates || res.carry[mr.BlockScore] != OutputKey("r-park-1", mr.BlockScore) {
		t.Fatalf("%+v gates %d -> %d", res, gates, g.gates)
	}
	if g.objects.Objects[OutputKey("r-park-1", mr.BlockScore)] != scoreBefore {
		t.Fatal("the resume changed an earlier output")
	}
	if !strings.Contains(g.objects.Objects[OutputKey("r-park-1-resume", mr.BlockSend)], "was approved") {
		t.Fatal("the resumed send did not read the approval")
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: rec.RecipeID, Kind: mr.MoveRetire, To: mr.Pointer{RecipeVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.ResumeInput(ctx, rec.RecipeID, mr.FlowScore, "r-park-2", "r-park-2-resume"); !errors.Is(err, mr.ErrPointer) {
		t.Fatalf("a resume after a rollback: %v", err)
	}
}

func TestThreeFailedScheduledRunsPauseAndAParkedRunDoesNotCount(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := loadFixture(t, "nyc-yellow-busy-zone-hours")
	g.live(t, rec)
	park := scoreInput(rec, "r-wait")
	park.Trigger = mr.TriggerSchedule
	if res := g.drive(t, park, "e0"); res.state != "parked" {
		t.Fatalf("%+v", res)
	}
	for i := 1; i <= 3; i++ {
		in := scoreInput(rec, fmt.Sprintf("r-fail-%d", i))
		in.Trigger, in.Stub = mr.TriggerSchedule, &mr.StubPlan{Permanent: mr.BlockFilter}
		if res := g.drive(t, in, fmt.Sprintf("e%d", i)); res.state != mr.RunFailed {
			t.Fatalf("%+v", res)
		}
	}
	f, _ := g.store.GetFails(ctx, rec.RecipeID, mr.FlowScore)
	if f.Count != 3 || !f.Paused {
		t.Fatalf("%+v", f)
	}
	res := g.drive(t, mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowScore, RunID: "r-paused", Trigger: mr.TriggerSchedule}, "e9")
	if res.refused == nil || !strings.Contains(res.refused.Error(), "paused after 3 failed runs") {
		t.Fatalf("%+v", res)
	}
	if res := g.drive(t, scoreInput(rec, "r-by-hand"), "e10"); res.state != "parked" {
		t.Fatalf("a person's run is not paused: %+v", res)
	}
}

func TestAScoreFlowOnANonLiveVersionIsRefused(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	if err := g.store.PutVersion(ctx, rec, mr.Version{Version: 2, MadeBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	in := scoreInput(rec, "r-nonlive")
	in.RecipeVersion = 2
	res := g.drive(t, in, "e1")
	if res.refused == nil || !strings.Contains(res.refused.Error(), "only on the live recipe version") {
		t.Fatalf("%+v", res)
	}
	train := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RecipeVersion: 2, RunID: "r-train-2"}
	if res := g.drive(t, train, "e2"); res.state != "parked" {
		t.Fatalf("a non-live version trains and waits for Accept: %+v", res)
	}
	if err := g.store.ApproveRun(ctx, rec.RecipeID, mr.FlowTrain, "r-train-2", "owner"); err != nil {
		t.Fatal(err)
	}
	resume, err := g.store.ResumeInput(ctx, rec.RecipeID, mr.FlowTrain, "r-train-2", "r-train-2-accept")
	if err != nil {
		t.Fatal(err)
	}
	if res := g.drive(t, resume, "e3"); res.state != mr.RunPassed {
		t.Fatalf("%+v", res)
	}
	if live, _ := g.store.GetLive(ctx, rec.RecipeID); live.RecipeVersion != 2 {
		t.Fatalf("live %+v", live)
	}
}

func TestBadRequests(t *testing.T) {
	g := newRig(t)
	ctx := context.Background()
	for _, in := range []mr.FlowInput{{}, {RecipeID: "r", RunID: "x", Flow: "nap"}, {RecipeID: "r", RunID: "x", Flow: mr.FlowScore, Mode: "dream"},
		{RecipeID: "r", RunID: "x", Flow: mr.FlowScore, Trigger: mr.TriggerSchedule}, {RecipeID: "r", RunID: "x", Flow: mr.FlowScore, RecipeVersion: 4}} {
		if _, err := g.r.Handle(ctx, Request{Op: OpStart, Input: in}); !errors.As(AsLambdaError(err), new(*RunRefused)) {
			t.Errorf("%+v: %v", in, err)
		}
	}
	if _, err := g.r.Handle(ctx, Request{Op: "dance"}); err == nil {
		t.Fatal("an unknown op ran")
	}
	if AsLambdaError(nil) != nil || !errors.As(AsLambdaError(errors.New("x")), new(*BlockTransient)) {
		t.Fatal("lambda errors")
	}
	if errorWords(json.RawMessage(`{"Error":"BlockPermanent","Cause":"{\"errorMessage\":\"no rows\"}"}`)) != "no rows" || errorWords(json.RawMessage(`x`)) != "x" {
		t.Fatal("error words")
	}
	if _, err := g.r.Handle(ctx, Request{Op: OpCollect, Input: mr.FlowInput{RunID: "x"}, Block: mr.BlockScore}); err == nil {
		t.Fatal("collected a missing output")
	}
	if AlarmName("dev", "r") != "ceap-dev-recipe-r-failed" || seconds(Envelope{}) != 0 {
		t.Fatal("names")
	}
}

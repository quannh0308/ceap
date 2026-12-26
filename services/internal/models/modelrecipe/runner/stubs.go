package runner

import (
	"context"
	"fmt"
	"slices"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const StubUSD = 0.001

func parseTime(s string) (time.Time, error) { return time.Parse(time.RFC3339, s) }

func table(name string) map[string]any { return map[string]any{"table": name, "snapshot": nil} }

var stubData = map[string]map[string]any{
	mr.BlockData:     {"rows": table("stub_rows"), "rowCount": 100, "timeColumn": "at", "filtersApplied": []any{}},
	mr.BlockFeatures: {"features": table("stub_features"), "columns": []any{"a", "b"}, "keyColumns": []any{"k"}, "asOf": "as_of"},
	mr.BlockTarget:   {"examples": table("stub_examples"), "positives": 60, "negatives": 40},
	mr.BlockTrain:    {"model": []any{"models/stub/trees.json"}, "params": map[string]any{}},
	mr.BlockJudge:    {"metrics": map[string]any{"gain": 0.2}, "bar": "stub bar", "passed": true, "sentence": "stub judge"},
	mr.BlockScore:    {"scores": table("stub_scores"), "rows": 100, "units": 100, "scoredAt": "2026-12-22T03:00:00Z", "modelRef": "stub"},
	mr.BlockStore:    {"scoreTable": "stub_scores", "rows": 100, "units": 100},
	mr.BlockMonitor:  {"psiScore": 0.01, "flag": false, "experimentStarted": false},
	mr.BlockFilter:   {"kept": table("stub_kept"), "rejects": table("stub_rejects"), "rejectedBy": map[string]any{"opted_out": 2, "bad_score": 1}},
	mr.BlockSelect:   {"picked": table("stub_picked"), "pickedCount": 10, "rule": "stub", "droppedPairs": []any{}},
	mr.BlockArm:      {"targetList": table("stub_targets"), "listDate": "2026-12-22", "treated": 8, "holdout": 2},
	mr.BlockMeasure:  {"listsMeasured": []any{}, "windowDone": false, "sentence": "measuring, 0 of 28 days"},
	mr.BlockSetup:    {"proposed": map[string]any{}, "changedBlocks": []any{}, "trialPlan": []any{}},
	mr.BlockTrial:    {"trials": []any{}, "costSoFar": 0},
	mr.BlockCompare:  {"rows": []any{}},
	mr.BlockPromote:  {"promoted": nil, "reason": "stub: no trial ran"},
}

func StubHandlers() map[string]Handler {
	out := map[string]Handler{}
	for _, flow := range []string{mr.FlowTrain, mr.FlowScore, mr.FlowExperiment} {
		for _, b := range mr.Flows[flow] {
			out[b] = StubHandler(b)
		}
	}
	return out
}

func StubHandler(block string) Handler {
	h := Handler{Kind: KindLambda, Run: RunStub}
	if block == mr.BlockArm {
		h.Kind = KindArm
	}
	if block == mr.BlockScore || block == mr.BlockTrain {
		h.USD, h.Minutes = StubUSD, 5
	}
	return h
}

func RunStub(ctx context.Context, b *BlockInput) (Output, error) {
	if err := stubFaults(b); err != nil {
		return Output{}, err
	}
	if err := readDeclared(b); err != nil {
		return Output{}, err
	}
	switch b.Block {
	case mr.BlockSend:
		return stubSend(b)
	case mr.BlockAccept:
		return stubAccept(ctx, b)
	}
	data := map[string]any{}
	for k, v := range stubData[b.Block] {
		data[k] = v
	}
	out := Output{Data: data, Counts: Counts{In: 100, Out: 100}, Sentence: fmt.Sprintf("Stub %s block, version %d.", b.Block, b.Version.Version)}
	if b.Block == mr.BlockFilter {
		out.Counts = Counts{In: 100, Out: 97, Rejected: 3}
		out.RejectedBy = map[string]int64{"opted_out": 2, "bad_score": 1}
	}
	return out, nil
}

func stubFaults(b *BlockInput) error {
	plan := b.Flow.Stub
	if plan == nil {
		return nil
	}
	if b.RetryCount < plan.TransientFails[b.Block] {
		return &BlockTransient{Words: fmt.Sprintf("ConcurrentRunsExceededException: stub start %d of the %s block was refused", b.RetryCount+1, b.Block)}
	}
	if plan.Permanent == b.Block {
		return &BlockPermanent{Words: "stub: the " + b.Block + " block failed on purpose"}
	}
	if plan.UndeclaredRead == b.Block {
		_, err := b.Side("zoneMap")
		return err
	}
	return nil
}

func readDeclared(b *BlockInput) error {
	c, _ := mr.ContractOf(b.Block)
	for _, s := range c.SideInputs {
		if !mr.SideApplies(b.Recipe, s) || s.From == mr.FromSecret && b.runner.Secrets == nil {
			continue
		}
		if _, err := b.Side(s.Name); err != nil {
			return err
		}
	}
	return nil
}

func stubSend(b *BlockInput) (Output, error) {
	data := map[string]any{"sent": 0, "deferred": 0, "failedCount": 0, "retried": 0, "practice": b.Flow.Mode == mr.ModePractice}
	if b.Flow.Mode == mr.ModePractice {
		return Output{Data: data, Sentence: "Practice: nothing was sent."}, nil
	}
	approval, err := b.Side("approval")
	if err != nil {
		return Output{}, err
	}
	needs := slices.Contains([]string{mr.ApproveEveryRun, mr.ApproveFirstRun}, b.Recipe.Approve)
	if needs && approval == nil {
		data["waiting"] = true
		return Output{State: StateWaitingApproval, Data: data, Sentence: "Waiting for your approval of this run's list."}, nil
	}
	return Output{Data: data, Sentence: "Stub send: the list was approved; a stub sends nothing."}, nil
}

func stubAccept(ctx context.Context, b *BlockInput) (Output, error) {
	live, err := b.runner.Store.GetLive(ctx, b.Flow.RecipeID)
	if err == nil && live.RecipeVersion == b.Flow.RecipeVersion {
		return Output{Data: map[string]any{"decision": "kept", "by": "rule"}, Sentence: "The live version is unchanged."}, nil
	}
	approval, err := b.Side("approval")
	if err != nil {
		return Output{}, err
	}
	a, ok := approval.(*mr.Approval)
	if !ok {
		return Output{State: StateWaitingAccept, Data: map[string]any{"decision": "waiting", "by": ""}, Sentence: "Waiting for your Accept of this version."}, nil
	}
	rec, err := b.runner.Store.Move(ctx, mr.MoveRequest{RecipeID: b.Flow.RecipeID, Kind: mr.MoveAccept,
		To: mr.Pointer{RecipeVersion: b.Flow.RecipeVersion, ModelVersion: b.Flow.ModelVersion}, By: a.By, Reason: "accepted on the recipe page"})
	if err != nil {
		return Output{}, Stopped("the accept did not move the live version", err)
	}
	return Output{Data: map[string]any{"decision": "accepted", "by": a.By, "move": rec.BackupKey}, Sentence: "Accepted by " + a.By + "."}, nil
}

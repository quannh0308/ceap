package runner

import (
	"context"
	"slices"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

// swapEverything would swap every block it is asked about and records which ones it was asked about.
func swapEverything(asked *[]string) func(context.Context, *BlockInput) (Handler, bool, error) {
	return func(_ context.Context, in *BlockInput) (Handler, bool, error) {
		*asked = append(*asked, in.Block)
		return Handler{Kind: KindLambda, Run: func(context.Context, *BlockInput) (Output, error) {
			return Output{}, &BlockPermanent{Words: "swapped " + in.Block}
		}}, true, nil
	}
}

func TestSwapIsNeverAskedAboutTrainJudgeAcceptOrTheSafetyBlocks(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	var asked []string
	g.r.Swap = swapEverything(&asked)
	for flow, blocks := range mr.Flows {
		in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: flow, RecipeVersion: 1, ModelVersion: 1, RunID: "r-" + flow, Mode: mr.ModeRun}
		for _, block := range blocks {
			if slices.Contains(Protected, block) {
				checkOwnHandler(t, g, in, block)
			}
		}
	}
	for _, b := range []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm} {
		if slices.Contains(asked, b) || !slices.Contains(Protected, b) {
			t.Errorf("Swap was asked about the %s block", b)
		}
	}
}

func TestASwappedGlueBlockMergesItsArgsAndCollectsThroughItsOwnCheck(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	g.r.Swap = func(_ context.Context, in *BlockInput) (Handler, bool, error) {
		if in.Block != mr.BlockScore {
			return Handler{}, false, nil
		}
		return Handler{Kind: KindGlue, Job: "ceap-dev-block-app", USD: 0.1, Minutes: 4, Args: map[string]string{"--app": "my-score"},
			Collect: func(context.Context, *BlockInput) (Output, error) {
				return Output{Data: map[string]any{"scores": map[string]any{"table": "t"}, "rows": 3}, Counts: Counts{In: 3, Out: 3}}, nil
			}}, true, nil
	}
	in := scoreInput(rec, "r-swap")
	prep, err := g.r.Handle(context.Background(), Request{Op: OpPrepare, Input: in, Block: mr.BlockScore, Carry: map[string]string{}})
	if err != nil || prep.Kind != KindGlue || prep.Job != "ceap-dev-block-app" || prep.Args["--app"] != "my-score" || prep.Args["--output_key"] == "" || prep.Gate == nil {
		t.Fatalf("%+v %v", prep, err)
	}
	res, err := g.r.Handle(context.Background(), Request{Op: OpCollect, Input: in, Block: mr.BlockScore, Carry: map[string]string{}})
	if err != nil || !strings.Contains(g.objects.Objects[res.OutputKey], `"rows":3`) {
		t.Fatalf("%+v %v", res, err)
	}
}

func checkOwnHandler(t *testing.T, g *rig, in mr.FlowInput, block string) {
	t.Helper()
	ctx := context.Background()
	req := Request{Op: OpPrepare, Input: in, Block: block, Carry: map[string]string{}}
	if prep, err := g.r.Handle(ctx, req); err == nil && prep.Kind == KindGlue {
		t.Errorf("%s: prepared as the swapped Glue job", block)
	}
	req.Op = OpRun
	if _, err := g.r.Handle(ctx, req); err != nil && strings.Contains(err.Error(), "swapped") {
		t.Errorf("%s ran the swapped handler: %v", block, err)
	}
}

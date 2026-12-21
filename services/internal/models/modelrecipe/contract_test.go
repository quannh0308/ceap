package modelrecipe

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func envelopeFor(block string, data map[string]any) []byte {
	c, _ := ContractOf(block)
	raw, _ := json.Marshal(map[string]any{
		"contract": c.Contract, "recipeId": "r", "recipeVersion": 1, "modelVersion": 0, "block": block, "blockVersion": 1, "source": "default",
		"runId": "run-1", "startedAt": "2026-12-22T03:00:04Z", "endedAt": "2026-12-22T03:01:51Z", "costUsd": 0.0, "state": "passed",
		"counts": map[string]any{"in": 1, "out": 1, "rejected": 0}, "error": nil, "carry": map[string]any{}, "sentence": "ok", "data": data,
	})
	return raw
}

func TestEveryFlowChainsOnItsContracts(t *testing.T) {
	r := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	for flow := range Flows {
		if p := ChainCheck(r, flow, FlowBlocks(flow, ModeRun), nil, func(SideInput) bool { return true }); len(p) > 0 {
			t.Errorf("%s: %v", flow, p)
		}
	}
	if got := FlowBlocks(FlowTrain, ModeTrial); len(got) != 5 {
		t.Fatalf("trial blocks %v", got)
	}
	sel, _ := ContractOf(BlockSelect)
	if s, ok := sel.Side("pairs"); !ok || !SideApplies(r, s) {
		t.Fatal("a peak select reads the stored pairs")
	}
	if _, ok := sel.Side("zoneMap"); ok {
		t.Fatal("select reads no zone map")
	}
	arm, _ := ContractOf(BlockArm)
	if s, _ := arm.Side("armSecret"); SideApplies(r, s) {
		t.Fatal("a zone-hour arm reads no secret")
	}
	for _, name := range []string{"scoreData", "currentFeatures", "outcomeRows"} {
		found := false
		for _, b := range []string{BlockScore, BlockMonitor, BlockMeasure} {
			c, _ := ContractOf(b)
			_, ok := c.Side(name)
			found = found || ok
		}
		if !found {
			t.Errorf("side input %s is not declared", name)
		}
	}
}

func TestSelectReadsPairsForEveryZoneHourRecipeAndNoneForPeople(t *testing.T) {
	sel, _ := ContractOf(BlockSelect)
	s, ok := sel.Side("pairs")
	if !ok || s.When != UnitZoneHour {
		t.Fatalf("select pairs side input %+v", s)
	}
	r := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	if b, err := json.Marshal(SelectSettings{Rule: "bottom_n_per_group"}); err == nil {
		r.Blocks[BlockSelect] = Block{Source: SourceDefault, Settings: b}
	}
	if !SideApplies(r, s) {
		t.Fatal("a zone-hour recipe whose rule is not peak still reads the stored pairs")
	}
	if SideApplies(loadRecipe(t, "retail-repeat-buyers"), s) {
		t.Fatal("a person recipe reads no pairs")
	}
}

func TestChainCheckRefusesASwappedBlockThatDoesNotFit(t *testing.T) {
	r := withBlock(loadRecipe(t, "nyc-yellow-busy-zone-hours"), BlockSelect, Block{Source: SourcePrompt, Version: 2})
	stored := func(_ string, v int) (string, error) {
		if v == 2 {
			return "features/1", nil
		}
		return "", errors.New("missing")
	}
	p := ChainCheck(r, FlowScore, FlowBlocks(FlowScore, ModeRun), stored, func(SideInput) bool { return true })
	if len(p) != 1 || !strings.Contains(p[0].Reason, "writes features/1, and the chain needs select/1") {
		t.Fatalf("%v", p)
	}
	missing := withBlock(r, BlockSelect, Block{Source: SourcePrompt, Version: 3})
	if p := ChainCheck(missing, FlowScore, FlowBlocks(FlowScore, ModeRun), stored, func(SideInput) bool { return true }); len(p) != 1 {
		t.Fatalf("%v", p)
	}
	noPairs := ChainCheck(loadRecipe(t, "nyc-yellow-busy-zone-hours"), FlowScore, FlowBlocks(FlowScore, ModeRun), nil, func(s SideInput) bool { return s.Name != "pairs" })
	if len(noPairs) != 2 || !strings.Contains(noPairs[0].Reason, "side input pairs") {
		t.Fatalf("%v", noPairs)
	}
	reordered := ChainCheck(r, FlowScore, []string{BlockScore, BlockSelect}, nil, func(SideInput) bool { return true })
	if len(reordered) == 0 || !strings.Contains(reordered[0].Reason, "reads filter/1") {
		t.Fatalf("%v", reordered)
	}
	if p := ChainCheck(r, FlowScore, []string{"cleanup"}, nil, nil); len(p) != 1 {
		t.Fatalf("%v", p)
	}
}

func TestOutputsAreCheckedAgainstTheirContract(t *testing.T) {
	good := envelopeFor(BlockSelect, map[string]any{"picked": map[string]any{"table": "t", "snapshot": 7}, "rule": "peak", "pickedCount": 10})
	if err := ValidateOutput(BlockSelect, good); err != nil {
		t.Fatal(err)
	}
	cases := map[string][]byte{
		"$.data.rule: is required":                    envelopeFor(BlockSelect, map[string]any{"picked": map[string]any{"table": "t"}}),
		"$.data.pickedCount: must be":                 envelopeFor(BlockSelect, map[string]any{"picked": map[string]any{"table": "t"}, "rule": "x", "pickedCount": 1.5}),
		"$.data.picked.extra: is not":                 envelopeFor(BlockSelect, map[string]any{"picked": map[string]any{"table": "t", "extra": 1}, "rule": "x"}),
		"$.data.decision: must be one of":             envelopeFor(BlockAccept, map[string]any{"decision": "maybe"}),
		"$.data.rejectedBy.opted_out":                 envelopeFor(BlockFilter, map[string]any{"kept": map[string]any{"table": "t"}, "rejectedBy": map[string]any{"opted_out": -1}}),
		"$.contract: must be select/1":                envelopeFor(BlockFeatures, map[string]any{"columns": []any{}}),
		"$.data.ci95[0]: must be":                     envelopeFor(BlockMeasure, map[string]any{"windowDone": true, "ci95": []any{"a"}}),
		"does not match its contract: unexpected end": []byte("{"),
	}
	for want, raw := range cases {
		block := BlockSelect
		switch {
		case strings.Contains(want, "decision"):
			block = BlockAccept
		case strings.Contains(want, "rejectedBy"):
			block = BlockFilter
		case strings.Contains(want, "ci95"):
			block = BlockMeasure
		}
		if err := ValidateOutput(block, raw); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
	if err := ValidateOutput("cleanup", good); err == nil {
		t.Fatal("a block with no contract passed")
	}
}

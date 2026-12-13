package agent

import (
	"context"
	"encoding/json"
	"testing"

	"pgregory.net/rapid"
)

var writeRoutes = []string{"start_run", "approve_run", "put_program_actions", "create_program", "install_app", "uninstall_app"}

func TestPropertyOnlyReadToolsAndProposeChangeRun(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		names := append([]string{"get_run", "explain_dataset", ProposeTool}, writeRoutes...)
		n := rapid.IntRange(1, 30).Draw(rt, "turns")
		turns := make([]turn, n)
		for i := range turns {
			name := rapid.SampledFrom(names).Draw(rt, "tool")
			turns[i] = turn{tool: name, args: `{"id":"x"}`}
			if name == ProposeTool {
				turns[i].args = proposal
			}
		}
		calls := map[string]int{}
		p, _ := newAgent(&fakeModel{turns: turns, tokens: 500}, &fakeBudget{cap: 1}, calls).Analyse(context.Background(), failedRun)
		for name := range calls {
			if name != "get_run" && name != "explain_dataset" {
				rt.Fatalf("called %s", name)
			}
		}
		if p.ToolCalls > MaxToolCalls {
			rt.Fatalf("%d tool calls", p.ToolCalls)
		}
	})
}

func TestPropertyDailyCostNeverExceedsTheBudget(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		budget := &fakeBudget{cap: rapid.Float64Range(0.0001, 0.01).Draw(rt, "cap")}
		items := rapid.IntRange(1, 20).Draw(rt, "items")
		tokens := int32(rapid.IntRange(0, 3000).Draw(rt, "tokens"))
		for i := 0; i < items; i++ {
			a := newAgent(&fakeModel{tokens: tokens}, budget, map[string]int{})
			_, _ = a.Analyse(context.Background(), failedRun)
		}
		if budget.spent > budget.cap+1e-12 {
			rt.Fatalf("spent %f over cap %f", budget.spent, budget.cap)
		}
	})
}

func TestProposeSchemaIsValidJSON(t *testing.T) {
	var v map[string]any
	if err := json.Unmarshal(proposeSchema, &v); err != nil {
		t.Fatal(err)
	}
}

package agent

import (
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const incidentsFile = "testdata/incidents.json"

var evalTools = []string{"get_run", "list_runs", "explain_dataset", "explain_app", "explain_action", "get_readout", "list_findings", "list_gaps", "list_apps"}

type recordedTurn struct {
	Tool string          `json:"tool,omitempty"`
	Args json.RawMessage `json:"args,omitempty"`
	Text string          `json:"text,omitempty"`
}

type incident struct {
	Name     string            `json:"name"`
	Item     Item              `json:"item"`
	Expected string            `json:"expected"`
	Replies  map[string]string `json:"replies"`
	Turns    []recordedTurn    `json:"turns,omitempty"`
	Got      string            `json:"got,omitempty"`
}

func readIncidents(t *testing.T) []incident {
	t.Helper()
	raw, err := os.ReadFile(incidentsFile)
	if err != nil {
		t.Fatal(err)
	}
	var out []incident
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func buildEvalTools(inc *incident, calls map[string]int) []Tool {
	tools := make([]Tool, 0, len(evalTools))
	for _, name := range evalTools {
		tools = append(tools, Tool{Name: name, Description: "Read " + name + ".", Schema: idSchemaForEval,
			Call: func(context.Context, json.RawMessage) (string, error) {
				calls[name]++
				if reply, ok := inc.Replies[name]; ok {
					return reply, nil
				}
				return `{"code":"not_found","message":"nothing recorded"}`, nil
			}})
	}
	return tools
}

var idSchemaForEval = json.RawMessage(`{"type":"object","properties":{"id":{"type":"string"}}}`)

type replayModel struct{ turns []recordedTurn }

func (r *replayModel) Converse(context.Context, *bedrockruntime.ConverseInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	t := recordedTurn{Text: "done"}
	if len(r.turns) > 0 {
		t, r.turns = r.turns[0], r.turns[1:]
	}
	msg := types.Message{Role: types.ConversationRoleAssistant, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: t.Text}}}
	if t.Tool != "" {
		var v any
		_ = json.Unmarshal(t.Args, &v)
		msg.Content = []types.ContentBlock{&types.ContentBlockMemberToolUse{Value: types.ToolUseBlock{ToolUseId: aws.String("t"), Name: aws.String(t.Tool), Input: document.NewLazyDocument(v)}}}
	}
	usage := &types.TokenUsage{InputTokens: aws.Int32(1500), OutputTokens: aws.Int32(150)}
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: msg}, Usage: usage}, nil
}

func runIncident(model Converser, inc *incident) Proposal {
	calls := map[string]int{}
	a := &Agent{Model: model, ModelID: "eval", Tools: buildEvalTools(inc, calls), Budget: &fakeBudget{cap: 1},
		Prices: Prices{InputPerMillion: 0.06, OutputPerMillion: 0.24}, Now: (&clock{}).now}
	p, _ := a.Analyse(context.Background(), inc.Item)
	return p
}

func TestIncidentEvaluationSetReplaysRecordedTurns(t *testing.T) {
	incidents := readIncidents(t)
	if len(incidents) < 15 {
		t.Fatalf("the evaluation set has %d incidents, want at least 15", len(incidents))
	}
	hits := 0
	for i := range incidents {
		inc := &incidents[i]
		if len(inc.Turns) == 0 {
			t.Fatalf("%s has no recorded turns: run go test -tags eval -run TestLiveIncidents -update", inc.Name)
		}
		p := runIncident(&replayModel{turns: inc.Turns}, inc)
		if p.Cause != inc.Got {
			t.Errorf("%s: replay gives %s, the recording gave %s", inc.Name, p.Cause, inc.Got)
		}
		if p.Cause == inc.Expected {
			hits++
		}
	}
	rate := float64(hits) / float64(len(incidents))
	t.Logf("incident hit rate: %d of %d (%.0f%%)", hits, len(incidents), rate*100)
	if rate < 0.6 {
		t.Fatalf("hit rate %.2f is below 0.60", rate)
	}
}

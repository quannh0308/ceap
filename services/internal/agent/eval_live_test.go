//go:build eval

package agent

import (
	"context"
	"encoding/json"
	"flag"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

var update = flag.Bool("update", false, "write the recorded turns back to the incident file")

type recordingModel struct {
	inner Converser
	turns []recordedTurn
	usage types.TokenUsage
}

func (r *recordingModel) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	out, err := r.inner.Converse(ctx, in, opts...)
	if err != nil {
		return out, err
	}
	if out.Usage != nil {
		r.usage.InputTokens = aws.Int32(aws.ToInt32(r.usage.InputTokens) + aws.ToInt32(out.Usage.InputTokens))
		r.usage.OutputTokens = aws.Int32(aws.ToInt32(r.usage.OutputTokens) + aws.ToInt32(out.Usage.OutputTokens))
	}
	msg, _ := out.Output.(*types.ConverseOutputMemberMessage)
	uses := readToolUses(msg.Value)
	if len(uses) == 0 {
		r.turns = append(r.turns, recordedTurn{Text: describeMessage(msg.Value)[0]})
		return out, nil
	}
	args, _ := encodeInput(uses[0].Input)
	r.turns = append(r.turns, recordedTurn{Tool: aws.ToString(uses[0].Name), Args: args})
	return out, nil
}

func TestLiveIncidents(t *testing.T) {
	cfg, err := awsconfig.LoadDefaultConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	client := bedrockruntime.NewFromConfig(cfg)
	modelID := os.Getenv("CEAP_EVAL_MODEL")
	if modelID == "" {
		modelID = "amazon.nova-lite-v1:0"
	}
	incidents := readIncidents(t)
	hits, cost := 0, 0.0
	for i := range incidents {
		inc := &incidents[i]
		rec := &recordingModel{inner: client}
		calls := map[string]int{}
		a := &Agent{Model: rec, ModelID: modelID, Tools: buildEvalTools(inc, calls), Budget: &fakeBudget{cap: 0.05},
			Prices: Prices{InputPerMillion: 0.06, OutputPerMillion: 0.24}, Now: time.Now}
		p, _ := a.Analyse(context.Background(), inc.Item)
		inc.Turns, inc.Got = rec.turns, p.Cause
		cost += p.CostUSD
		if p.Cause == inc.Expected {
			hits++
		}
		t.Logf("%s: expected %s, got %s (%s), %d tool calls, $%.5f", inc.Name, inc.Expected, p.Cause, p.Confidence, p.ToolCalls, p.CostUSD)
	}
	t.Logf("live hit rate %d of %d, total cost $%.5f", hits, len(incidents), cost)
	if *update {
		out, _ := json.MarshalIndent(incidents, "", "  ")
		if err := os.WriteFile(incidentsFile, append(out, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

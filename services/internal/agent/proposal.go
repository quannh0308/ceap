package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const (
	ProposeTool     = "propose_change"
	StatusAnalysing = "analysing"
	StatusOpen      = "open"
	StatusPaused    = "paused"
	StatusAccepted  = "accepted"
	StatusDismissed = "dismissed"
	maxFieldLength  = 600
	maxEvidence     = 6
)

var Causes = []string{
	"gap_sql_error", "dataset_not_ready", "schema_not_confirmed", "connection_failed",
	"secret_missing", "budget_exhausted", "app_install_failed", "connector_source_unreachable",
	"readout_holdout_too_small", "unknown",
}

type Proposal struct {
	ItemID     string    `json:"itemId" dynamodbav:"itemId"`
	Kind       string    `json:"kind" dynamodbav:"kind"`
	Subject    string    `json:"subject" dynamodbav:"subject"`
	Cause      string    `json:"cause" dynamodbav:"cause"`
	What       string    `json:"what" dynamodbav:"what"`
	Why        string    `json:"why" dynamodbav:"why"`
	Evidence   []string  `json:"evidence" dynamodbav:"evidence"`
	Change     string    `json:"change" dynamodbav:"change"`
	Effect     string    `json:"effect" dynamodbav:"effect"`
	Confidence string    `json:"confidence" dynamodbav:"confidence"`
	Status     string    `json:"status" dynamodbav:"status"`
	ToolCalls  int       `json:"toolCalls" dynamodbav:"toolCalls"`
	CostUSD    float64   `json:"costUsd" dynamodbav:"costUsd"`
	CreatedAt  time.Time `json:"createdAt" dynamodbav:"createdAt"`
	DecidedBy  string    `json:"decidedBy,omitempty" dynamodbav:"decidedBy,omitempty"`
	DecidedAt  time.Time `json:"decidedAt,omitzero" dynamodbav:"decidedAt,omitempty"`
}

func readProposal(use types.ToolUseBlock) Proposal {
	var p Proposal
	raw, err := encodeInput(use.Input)
	if err == nil {
		err = json.Unmarshal(raw, &p)
	}
	if err != nil {
		return Proposal{Cause: "unknown", What: "The agent returned a proposal it could not read.", Confidence: "low"}
	}
	return cleanProposal(p)
}

func cleanProposal(p Proposal) Proposal {
	p.What, p.Why = clip(p.What), clip(p.Why)
	p.Change, p.Effect = clip(p.Change), clip(p.Effect)
	if len(p.Evidence) > maxEvidence {
		p.Evidence = p.Evidence[:maxEvidence]
	}
	if !contains(Causes, p.Cause) {
		p.Cause = "unknown"
	}
	if !contains([]string{"low", "medium", "high"}, p.Confidence) {
		p.Confidence = "low"
	}
	p.Status = ""
	return p
}

func limitProposal(item Item, calls int) Proposal {
	return Proposal{Cause: "unknown", Confidence: "low",
		What:   fmt.Sprintf("The agent stopped after %d tool calls or %s without a clear cause for %s.", calls, MaxDuration, item.Subject),
		Change: "Open the item and look at it yourself."}
}

func pausedProposal(item Item) Proposal {
	return Proposal{Cause: "unknown", Confidence: "low", Status: StatusPaused,
		What: "The agent is paused for today: its daily budget is used up. " + describeItem(item)}
}

func failedProposal(item Item, err error) Proposal {
	return Proposal{Cause: "unknown", Confidence: "low",
		What: "The agent could not analyse " + item.Subject + ".", Why: clip(err.Error()),
		Change: "Open the item and look at it yourself."}
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxFieldLength {
		return s[:maxFieldLength]
	}
	return s
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

func readToolUses(m types.Message) []types.ToolUseBlock {
	var uses []types.ToolUseBlock
	for _, c := range m.Content {
		if u, ok := c.(*types.ContentBlockMemberToolUse); ok {
			uses = append(uses, u.Value)
		}
	}
	return uses
}

func encodeInput(input any) (json.RawMessage, error) {
	if input == nil {
		return json.RawMessage("{}"), nil
	}
	if d, ok := input.(document.Interface); ok {
		b, err := d.MarshalSmithyDocument()
		if err != nil {
			return nil, fmt.Errorf("read tool input: %w", err)
		}
		return b, nil
	}
	b, err := json.Marshal(input)
	if err != nil {
		return nil, fmt.Errorf("read tool input: %w", err)
	}
	return b, nil
}

func userText(s string) types.Message {
	return types.Message{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: s}}}
}

func (p Prices) estimate(messages []types.Message) float64 {
	chars := len(SystemPrompt)
	for _, m := range messages {
		b, _ := json.Marshal(describeMessage(m))
		chars += len(b)
	}
	in := float64(chars/3 + 1500)
	return (in*p.InputPerMillion + maxOutTokens*p.OutputPerMillion) / 1e6
}

func (p Prices) cost(out *bedrockruntime.ConverseOutput) float64 {
	if out == nil || out.Usage == nil {
		return 0
	}
	in, o := float64(aws.ToInt32(out.Usage.InputTokens)), float64(aws.ToInt32(out.Usage.OutputTokens))
	return (in*p.InputPerMillion + o*p.OutputPerMillion) / 1e6
}

func describeMessage(m types.Message) []string {
	var parts []string
	for _, c := range m.Content {
		switch v := c.(type) {
		case *types.ContentBlockMemberText:
			parts = append(parts, v.Value)
		case *types.ContentBlockMemberToolResult:
			parts = append(parts, describeResult(v.Value))
		case *types.ContentBlockMemberToolUse:
			raw, _ := encodeInput(v.Value.Input)
			parts = append(parts, string(raw))
		}
	}
	return parts
}

func describeResult(r types.ToolResultBlock) string {
	var b strings.Builder
	for _, c := range r.Content {
		if t, ok := c.(*types.ToolResultContentBlockMemberText); ok {
			b.WriteString(t.Value)
		}
	}
	return b.String()
}

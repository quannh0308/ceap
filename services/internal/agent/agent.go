package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const (
	MaxToolCalls   = 20
	MaxDuration    = 2 * time.Minute
	MaxModelErrors = 2
	maxOutTokens   = 1200
)

var ErrPaused = errors.New("the agent budget for today is used up")

type Converser interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

// Tool is one read tool the agent may call. Call must not change state.
type Tool struct {
	Name        string
	Description string
	Schema      json.RawMessage
	Call        func(ctx context.Context, args json.RawMessage) (string, error)
}

type Item struct {
	ID      string `json:"itemId"`
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
	Detail  string `json:"detail"`
}

type Budget interface {
	Reserve(ctx context.Context, day string, usd float64) (bool, error)
	Settle(ctx context.Context, day string, deltaUSD float64, toolCalls int) error
}

type Prices struct {
	InputPerMillion  float64
	OutputPerMillion float64
}

type Agent struct {
	Model   Converser
	ModelID string
	Tools   []Tool
	Budget  Budget
	Prices  Prices
	Now     func() time.Time
}

type run struct {
	agent     *Agent
	item      Item
	messages  []types.Message
	toolCalls int
	cost      float64
	errors    int
	deadline  time.Time
}

func (a *Agent) Analyse(ctx context.Context, item Item) (Proposal, error) {
	r := &run{agent: a, item: item, deadline: a.Now().Add(MaxDuration)}
	r.messages = []types.Message{userText(describeItem(item))}
	for {
		if r.toolCalls >= MaxToolCalls || !a.Now().Before(r.deadline) {
			return r.finish(limitProposal(item, r.toolCalls)), nil
		}
		out, err := r.converse(ctx)
		if errors.Is(err, ErrPaused) {
			return r.finish(pausedProposal(item)), err
		}
		if err != nil {
			r.errors++
			if r.errors > MaxModelErrors {
				return r.finish(failedProposal(item, err)), nil
			}
			continue
		}
		if p, done := r.handleTurn(ctx, out); done {
			return r.finish(p), nil
		}
	}
}

func (r *run) finish(p Proposal) Proposal {
	p.ItemID, p.Kind, p.Subject = r.item.ID, r.item.Kind, r.item.Subject
	p.ToolCalls, p.CostUSD = r.toolCalls, r.cost
	p.CreatedAt = r.agent.Now().UTC()
	if p.Status == "" {
		p.Status = StatusOpen
	}
	return p
}

func (r *run) converse(ctx context.Context) (*bedrockruntime.ConverseOutput, error) {
	day := r.agent.Now().UTC().Format(time.DateOnly)
	reserve := r.agent.Prices.estimate(r.messages)
	ok, err := r.agent.Budget.Reserve(ctx, day, reserve)
	if err != nil {
		return nil, fmt.Errorf("reserve budget: %w", err)
	}
	if !ok {
		return nil, ErrPaused
	}
	callCtx, cancel := context.WithDeadline(ctx, r.deadline)
	defer cancel()
	out, err := r.agent.Model.Converse(callCtx, r.buildInput())
	spent := r.agent.Prices.cost(out)
	r.cost += spent
	if serr := r.agent.Budget.Settle(ctx, day, spent-reserve, 0); serr != nil {
		return nil, fmt.Errorf("settle budget: %w", serr)
	}
	if err != nil {
		return nil, fmt.Errorf("converse: %w", err)
	}
	return out, nil
}

func (r *run) buildInput() *bedrockruntime.ConverseInput {
	return &bedrockruntime.ConverseInput{
		ModelId:         aws.String(r.agent.ModelID),
		System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: SystemPrompt}},
		Messages:        r.messages,
		ToolConfig:      buildToolConfig(r.agent.Tools),
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(maxOutTokens), Temperature: aws.Float32(0)},
	}
}

func (r *run) handleTurn(ctx context.Context, out *bedrockruntime.ConverseOutput) (Proposal, bool) {
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return failedProposal(r.item, errors.New("the model returned no message")), true
	}
	r.messages = append(r.messages, msg.Value)
	uses := readToolUses(msg.Value)
	if len(uses) == 0 {
		r.messages = append(r.messages, userText(reminder))
		r.toolCalls++
		return Proposal{}, false
	}
	results := make([]types.ContentBlock, 0, len(uses))
	for _, use := range uses {
		if aws.ToString(use.Name) == ProposeTool {
			return readProposal(use), true
		}
		results = append(results, r.callTool(ctx, use))
	}
	r.messages = append(r.messages, types.Message{Role: types.ConversationRoleUser, Content: results})
	return Proposal{}, false
}

func (r *run) callTool(ctx context.Context, use types.ToolUseBlock) types.ContentBlock {
	r.toolCalls++
	text := r.runTool(ctx, aws.ToString(use.Name), use.Input)
	return &types.ContentBlockMemberToolResult{Value: types.ToolResultBlock{
		ToolUseId: use.ToolUseId,
		Content:   []types.ToolResultContentBlock{&types.ToolResultContentBlockMemberText{Value: WrapResult(text)}},
	}}
}

func (r *run) runTool(ctx context.Context, name string, input any) string {
	for _, t := range r.agent.Tools {
		if t.Name != name {
			continue
		}
		args, err := encodeInput(input)
		if err != nil {
			return "error: " + err.Error()
		}
		out, err := t.Call(ctx, args)
		if err != nil {
			return "error: " + err.Error()
		}
		return out
	}
	return "error: no tool named " + name
}

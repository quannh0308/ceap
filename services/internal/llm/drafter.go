package llm

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const (
	DraftTimeout         = 12 * time.Second
	maxDraftOutputTokens = 3000
)

var ErrUnavailable = errors.New("the model is throttled or unavailable")

type DraftReply struct {
	Text string
}

type BedrockDrafter struct {
	client  Converser
	modelID string
	timeout time.Duration
}

func NewBedrockDrafter(c Converser, modelID string) *BedrockDrafter {
	return &BedrockDrafter{client: c, modelID: modelID, timeout: DraftTimeout}
}

func (b *BedrockDrafter) DraftSpec(ctx context.Context, p Prompt) (DraftReply, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	out, err := b.client.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId: aws.String(b.modelID),
		System:  []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: p.System}},
		Messages: []types.Message{{
			Role:    types.ConversationRoleUser,
			Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: p.User}},
		}},
		InferenceConfig: &types.InferenceConfiguration{Temperature: aws.Float32(0), MaxTokens: aws.Int32(maxDraftOutputTokens)},
	})
	if err != nil {
		return DraftReply{}, fmt.Errorf("draft spec: %w: %w", ErrUnavailable, err)
	}
	message, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return DraftReply{}, nil
	}
	var text strings.Builder
	for _, block := range message.Value.Content {
		if t, ok := block.(*types.ContentBlockMemberText); ok {
			text.WriteString(t.Value)
		}
	}
	return DraftReply{Text: text.String()}, nil
}

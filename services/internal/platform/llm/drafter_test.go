package llm

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

func textOutput(parts ...string) *bedrockruntime.ConverseOutput {
	var content []types.ContentBlock
	for _, p := range parts {
		content = append(content, &types.ContentBlockMemberText{Value: p})
	}
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: content}}}
}

func TestBedrockDrafterJoinsTheTextBlocks(t *testing.T) {
	f := &fakeConverser{replies: []reply{{out: textOutput("```yaml\n", "a: 1\n```")}}}
	got, err := NewBedrockDrafter(f, "model-x").DraftSpec(context.Background(), Prompt{System: "s", User: "u"})
	if err != nil || got.Text != "```yaml\na: 1\n```" {
		t.Fatalf("reply %q, err %v", got.Text, err)
	}
	in := f.inputs[0]
	if aws.ToString(in.ModelId) != "model-x" || in.ToolConfig != nil || aws.ToFloat32(in.InferenceConfig.Temperature) != 0 {
		t.Fatalf("input = %+v", in)
	}
}

func TestBedrockDrafterErrors(t *testing.T) {
	f := &fakeConverser{replies: []reply{{err: &types.ThrottlingException{}}}}
	if _, err := NewBedrockDrafter(f, "m").DraftSpec(context.Background(), Prompt{}); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	hang := &fakeConverser{replies: []reply{{hang: true}}}
	d := NewBedrockDrafter(hang, "m")
	d.timeout = time.Millisecond
	if _, err := d.DraftSpec(context.Background(), Prompt{}); !errors.Is(err, ErrUnavailable) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	empty := &fakeConverser{replies: []reply{{out: &bedrockruntime.ConverseOutput{}}}}
	if got, err := NewBedrockDrafter(empty, "m").DraftSpec(context.Background(), Prompt{}); err != nil || got.Text != "" {
		t.Fatalf("reply %q, err %v", got.Text, err)
	}
}

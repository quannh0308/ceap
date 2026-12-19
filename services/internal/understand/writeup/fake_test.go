package writeup

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const wordsModel = "us.anthropic.claude-haiku-4-5-20251001-v1:0"

// fakeConverser answers each call with the next reply it holds, or with the request's own texts when it has none;
// it keeps every request it saw.
type fakeConverser struct {
	replies  []func(request) string
	requests []request
	fail     bool
}

func (f *fakeConverser) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	var req request
	text := in.Messages[0].Content[0].(*types.ContentBlockMemberText).Value
	if err := json.Unmarshal([]byte(text), &req); err != nil {
		return nil, err
	}
	f.requests = append(f.requests, req)
	usage := &types.TokenUsage{InputTokens: aws.Int32(4000), OutputTokens: aws.Int32(600)}
	if f.fail {
		return &bedrockruntime.ConverseOutput{Usage: usage}, errors.New("throttled")
	}
	answer := echo(req)
	if len(f.replies) > 0 {
		answer = f.replies[0](req)
		f.replies = f.replies[1:]
	}
	return &bedrockruntime.ConverseOutput{Usage: usage,
		Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: answer}}}}}, nil
}

// echo is a reply that gives every item back as its template text.
func echo(req request) string {
	r := reply{}
	for _, s := range req.Sections {
		for _, it := range s.Items {
			r[s.ID] = append(r[s.ID], replyItem{Facts: []string{it.ID}, Text: it.Text})
		}
	}
	body, _ := json.Marshal(r)
	return string(body)
}

package llm

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

type usageList struct{ got []Usage }

func (u *usageList) RecordModel(_ context.Context, x Usage) { u.got = append(u.got, x) }

type meteredInner struct{ fail bool }

func (m meteredInner) Converse(context.Context, *bedrockruntime.ConverseInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	if m.fail {
		return nil, errors.New("throttled")
	}
	return &bedrockruntime.ConverseOutput{Usage: &types.TokenUsage{InputTokens: aws.Int32(4000), OutputTokens: aws.Int32(600)}}, nil
}

func (meteredInner) InvokeModel(context.Context, *bedrockruntime.InvokeModelInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	return &bedrockruntime.InvokeModelOutput{Body: []byte(`{"embedding":[0.1],"inputTextTokenCount":17}`)}, nil
}

type famKey struct{}

func TestEveryTryIsRecordedWithItsTokensAndFamilyFailedOnesToo(t *testing.T) {
	rec := &usageList{}
	fam := func(ctx context.Context) string { s, _ := ctx.Value(famKey{}).(string); return s }
	ctx := context.WithValue(context.Background(), famKey{}, "nyc_yellow")
	m := NewMetered(meteredInner{}, rec, fam)
	if _, err := m.Converse(ctx, &bedrockruntime.ConverseInput{ModelId: aws.String("us.anthropic.claude-haiku-4-5-20251001-v1:0")}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InvokeModel(ctx, &bedrockruntime.InvokeModelInput{ModelId: aws.String("amazon.titan-embed-text-v2:0")}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewMetered(meteredInner{fail: true}, rec, nil).Converse(context.Background(), &bedrockruntime.ConverseInput{ModelId: aws.String("m")}); err == nil {
		t.Fatal("the failure was lost")
	}
	want := []Usage{
		{Model: "us.anthropic.claude-haiku-4-5-20251001-v1:0", Family: "nyc_yellow", In: 4000, Out: 600},
		{Model: "amazon.titan-embed-text-v2:0", Family: "nyc_yellow", In: 17, Embed: true},
		{Model: "m", Failed: true},
	}
	if len(rec.got) != 3 || rec.got[0] != want[0] || rec.got[1] != want[1] || rec.got[2] != want[2] {
		t.Fatalf("got %+v", rec.got)
	}
}

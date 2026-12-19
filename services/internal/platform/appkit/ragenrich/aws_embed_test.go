package ragenrich

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

type usageLog struct{ tries []llm.Usage }

func (u *usageLog) RecordModel(_ context.Context, x llm.Usage) { u.tries = append(u.tries, x) }

type bareBedrock struct{ fakeInvoke }

func (bareBedrock) Converse(context.Context, *bedrockruntime.ConverseInput, ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	return &bedrockruntime.ConverseOutput{}, nil
}

func TestTheEmbedderCallsTheMeteredEmbedSoEachEmbeddingIsCounted(t *testing.T) {
	body, _ := json.Marshal(map[string]any{"embedding": make([]float32, Dimension), "inputTextTokenCount": 9})
	log := &usageLog{}
	m := llm.NewMetered(&bareBedrock{fakeInvoke{body: body}}, log, func(context.Context) string { return "nyc_yellow" })
	if _, err := (BedrockEmbedder{Client: m, Model: "amazon.titan-embed-text-v2:0"}).Embed(context.Background(), "zone 132"); err != nil {
		t.Fatal(err)
	}
	if len(log.tries) != 1 || !log.tries[0].Embed || log.tries[0].In != 9 || log.tries[0].Family != "nyc_yellow" {
		t.Fatalf("tries %+v", log.tries)
	}
}

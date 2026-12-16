package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

var ErrPersonal = errors.New("the model input holds personal data")

type BedrockAPI interface {
	Converser
	InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error)
}

type GuardedClient struct {
	inner  BedrockAPI
	caller string
	logger *slog.Logger
}

func NewGuardedClient(inner BedrockAPI, caller string, logger *slog.Logger) *GuardedClient {
	return &GuardedClient{inner: inner, caller: caller, logger: logger}
}

func (g *GuardedClient) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	if err := g.check(ctx, collectConverseText(in)); err != nil {
		return nil, err
	}
	return g.inner.Converse(ctx, in, opts...)
}

func (g *GuardedClient) InvokeModel(ctx context.Context, in *bedrockruntime.InvokeModelInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	if err := g.check(ctx, collectJSONText(in.Body)); err != nil {
		return nil, err
	}
	return g.inner.InvokeModel(ctx, in, opts...)
}

func (g *GuardedClient) check(ctx context.Context, texts []string) error {
	for _, t := range texts {
		if kind, found := personal.FindInText(t); found {
			g.logger.WarnContext(ctx, "prompt_blocked", "caller", g.caller, "kind", kind)
			return ErrPersonal
		}
	}
	return nil
}

func collectConverseText(in *bedrockruntime.ConverseInput) []string {
	var texts []string
	for _, s := range in.System {
		if t, ok := s.(*types.SystemContentBlockMemberText); ok {
			texts = append(texts, t.Value)
		}
	}
	for _, m := range in.Messages {
		for _, block := range m.Content {
			texts = append(texts, collectBlockText(block)...)
		}
	}
	return texts
}

func collectBlockText(block types.ContentBlock) []string {
	switch b := block.(type) {
	case *types.ContentBlockMemberText:
		return []string{b.Value}
	case *types.ContentBlockMemberToolUse:
		return collectDocumentText(b.Value.Input)
	case *types.ContentBlockMemberToolResult:
		var texts []string
		for _, c := range b.Value.Content {
			texts = append(texts, collectResultText(c)...)
		}
		return texts
	}
	return nil
}

func collectResultText(c types.ToolResultContentBlock) []string {
	switch r := c.(type) {
	case *types.ToolResultContentBlockMemberText:
		return []string{r.Value}
	case *types.ToolResultContentBlockMemberJson:
		return collectDocumentText(r.Value)
	}
	return nil
}

func collectDocumentText(doc interface{ MarshalSmithyDocument() ([]byte, error) }) []string {
	if doc == nil {
		return nil
	}
	raw, err := doc.MarshalSmithyDocument()
	if err != nil {
		return []string{err.Error()}
	}
	return collectJSONText(raw)
}

func collectJSONText(raw []byte) []string {
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err != nil {
		return []string{string(raw)}
	}
	var texts []string
	walkJSON(value, &texts)
	return texts
}

func walkJSON(value any, texts *[]string) {
	switch v := value.(type) {
	case string:
		*texts = append(*texts, v)
	case []any:
		for _, item := range v {
			walkJSON(item, texts)
		}
	case map[string]any:
		for key, item := range v {
			*texts = append(*texts, key)
			walkJSON(item, texts)
		}
	case json.Number:
		*texts = append(*texts, v.String())
	}
}

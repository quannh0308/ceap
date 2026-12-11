package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

const (
	LabelTimeout     = 20 * time.Second
	MaxMeaningLength = 60
	maxReasons       = 5
	maxReasonLength  = 2000
	MaxSummaryLength = 300
	retryDelay       = time.Second
	maxOutputTokens  = 2000
)

var (
	ErrLabelFailed = errors.New("schema labeling failed")
	ErrBadOutput   = errors.New("schema labeling returned output that does not match the tool schema")
)

type Converser interface {
	Converse(ctx context.Context, in *bedrockruntime.ConverseInput, opts ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error)
}

type SchemaLabels struct {
	EntityKey  []string          `json:"entityKey"`
	TimeColumn string            `json:"timeColumn"`
	PIIColumns []string          `json:"piiColumns"`
	Meanings   map[string]string `json:"meanings"`
	Reasons    []string          `json:"reasons"`
	Summary    string            `json:"summary"`
}

type BedrockLabeler struct {
	client  Converser
	modelID string
	timeout time.Duration
	wait    func(context.Context, time.Duration) error
}

func NewBedrockLabeler(c Converser, modelID string) *BedrockLabeler {
	return &BedrockLabeler{client: c, modelID: modelID, timeout: LabelTimeout, wait: waitContext}
}

func waitContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func (b *BedrockLabeler) LabelSchema(ctx context.Context, p Prompt) (SchemaLabels, error) {
	ctx, cancel := context.WithTimeout(ctx, b.timeout)
	defer cancel()
	in := buildConverseInput(b.modelID, p)
	out, err := b.client.Converse(ctx, in)
	var throttled *types.ThrottlingException
	if errors.As(err, &throttled) {
		if err = b.wait(ctx, retryDelay); err == nil {
			out, err = b.client.Converse(ctx, in)
		}
	}
	if err != nil {
		return SchemaLabels{}, fmt.Errorf("label schema: %w: %w", ErrLabelFailed, err)
	}
	labels, err := readToolOutput(out)
	if err != nil {
		return SchemaLabels{}, fmt.Errorf("label schema: %w", err)
	}
	return cleanLabels(labels, p.Columns), nil
}

func buildConverseInput(modelID string, p Prompt) *bedrockruntime.ConverseInput {
	return &bedrockruntime.ConverseInput{
		ModelId: aws.String(modelID),
		System:  []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: p.System}},
		Messages: []types.Message{{
			Role:    types.ConversationRoleUser,
			Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: p.User}},
		}},
		InferenceConfig: &types.InferenceConfiguration{Temperature: aws.Float32(0), MaxTokens: aws.Int32(maxOutputTokens)},
		ToolConfig: &types.ToolConfiguration{
			Tools: []types.Tool{&types.ToolMemberToolSpec{Value: types.ToolSpecification{
				Name:        aws.String(SchemaToolName),
				Description: aws.String("Propose the entity key, time column, PII columns, column meanings and a one-sentence summary."),
				InputSchema: &types.ToolInputSchemaMemberJson{Value: document.NewLazyDocument(buildToolInputSchema())},
			}}},
			ToolChoice: &types.ToolChoiceMemberTool{Value: types.SpecificToolChoice{Name: aws.String(SchemaToolName)}},
		},
	}
}

func buildToolInputSchema() map[string]any {
	list := map[string]any{"type": "array", "items": map[string]any{"type": "string"}}
	return map[string]any{
		"type": "object",
		"properties": map[string]any{
			"entityKey":  list,
			"timeColumn": map[string]any{"type": "string"},
			"piiColumns": list,
			"meanings":   map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
			"reasons":    list,
			"summary":    map[string]any{"type": "string", "description": "One plain sentence: how many rows, of what, over which dates, one row per what."},
		},
		"required": []string{"entityKey", "timeColumn", "piiColumns", "meanings", "reasons"},
	}
}

func readToolOutput(out *bedrockruntime.ConverseOutput) (SchemaLabels, error) {
	message, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return SchemaLabels{}, ErrBadOutput
	}
	for _, block := range message.Value.Content {
		use, ok := block.(*types.ContentBlockMemberToolUse)
		if !ok || aws.ToString(use.Value.Name) != SchemaToolName || use.Value.Input == nil {
			continue
		}
		raw, err := use.Value.Input.MarshalSmithyDocument()
		if err != nil {
			return SchemaLabels{}, fmt.Errorf("%w: %w", ErrBadOutput, err)
		}
		var labels SchemaLabels
		if err := json.Unmarshal(raw, &labels); err != nil {
			return SchemaLabels{}, fmt.Errorf("%w: %w", ErrBadOutput, err)
		}
		return labels, nil
	}
	return SchemaLabels{}, ErrBadOutput
}

func cleanLabels(in SchemaLabels, columns []string) SchemaLabels {
	isKnown := func(name string) bool { return slices.Contains(columns, name) }
	out := SchemaLabels{
		EntityKey:  slices.DeleteFunc(slices.Clone(in.EntityKey), func(n string) bool { return !isKnown(n) }),
		PIIColumns: slices.DeleteFunc(slices.Clone(in.PIIColumns), func(n string) bool { return !isKnown(n) }),
		Meanings:   map[string]string{},
		Summary:    CleanText(in.Summary, MaxSummaryLength),
	}
	if isKnown(in.TimeColumn) {
		out.TimeColumn = in.TimeColumn
	}
	for name, meaning := range in.Meanings {
		if text := CleanText(meaning, MaxMeaningLength); isKnown(name) && text != "" {
			out.Meanings[name] = text
		}
	}
	for _, reason := range in.Reasons[:min(maxReasons, len(in.Reasons))] {
		if text := CleanText(reason, maxReasonLength); text != "" {
			out.Reasons = append(out.Reasons, text)
		}
	}
	return out
}

func CleanText(v string, limit int) string {
	fields := strings.FieldsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) })
	runes := []rune(strings.Join(fields, " "))
	return strings.TrimSpace(string(runes[:min(limit, len(runes))]))
}

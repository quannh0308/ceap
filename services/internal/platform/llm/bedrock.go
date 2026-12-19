package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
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
	LabelTimeout     = 45 * time.Second
	MaxMeaningLength = 60
	maxReasons       = 5
	maxReasonLength  = 2000
	MaxSummaryLength = 300
	MaxStoryPoints   = 3
	MaxStoryLength   = 400
	retryDelay       = time.Second
	maxOutputTokens  = 4000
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
	Story      Story             `json:"story"`
	Checks     []ProposedCheck   `json:"checks"`
	Needs      []ProposedNeed    `json:"needs"`
}

type ProposedNeed struct {
	What   string `json:"what"`
	Why    string `json:"why"`
	Column string `json:"column"`
	Type   string `json:"type"`
}

type ProposedCheck struct {
	Kind    string `json:"kind"`
	Column  string `json:"column"`
	Rule    string `json:"rule"`
	Explain string `json:"explain"`
}

type Story struct {
	About   []string `json:"about"`
	GoodFor []string `json:"goodFor"`
	RowNoun string   `json:"rowNoun"`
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
				Description: aws.String("Propose the entity key, time column, PII columns, column meanings, a one-sentence summary and a short story of the data."),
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
			"story": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"about":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "2 points of at most 35 words each, for a person new to the data: first what one row is, the size and the time span; then who and what it describes and where."},
					"rowNoun": map[string]any{"type": "string", "description": "The smallest thing one row records, as a short singular everyday phrase, such as product line on an invoice, taxi trip or card payment."},
					"goodFor": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "2 or 3 short points tied to the apps and action kinds in the facts, such as filling in missing descriptions with catalog-fill."},
				},
			},
			"needs": buildNeedsSchema(),
			"checks": map[string]any{"type": "array", "maxItems": 10, "items": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":    map[string]any{"type": "string", "enum": []string{"expected", "rule"}},
					"column":  map[string]any{"type": "string"},
					"rule":    map[string]any{"type": "string", "description": "One SQL boolean condition over this dataset's columns."},
					"explain": map[string]any{"type": "string", "description": "One plain sentence on why the rule holds."},
				},
				"required": []string{"kind", "column", "rule", "explain"},
			}},
		},
		"required": []string{"entityKey", "timeColumn", "piiColumns", "meanings", "reasons"},
	}
}

func buildNeedsSchema() map[string]any {
	text := map[string]any{"type": "string"}
	return map[string]any{"type": "array", "maxItems": 5, "items": map[string]any{
		"type": "object",
		"properties": map[string]any{
			"what": text, "why": text, "column": text,
			"type": map[string]any{"type": "string", "enum": []string{"string", "number", "date", "boolean"}},
		},
		"required": []string{"what", "why", "column", "type"},
	}}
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

// placeID is a column that names a place by id, such as a taxi zone: a coarse place shared by many rows, never a person.
var placeID = regexp.MustCompile(`(?i)(location|zone|station|borough)_?id$`)

func cleanLabels(in SchemaLabels, columns []string) SchemaLabels {
	isKnown := func(name string) bool { return slices.Contains(columns, name) }
	out := SchemaLabels{
		EntityKey:  slices.DeleteFunc(slices.Clone(in.EntityKey), func(n string) bool { return !isKnown(n) }),
		PIIColumns: slices.DeleteFunc(slices.Clone(in.PIIColumns), func(n string) bool { return !isKnown(n) || placeID.MatchString(n) }),
		Meanings:   map[string]string{},
		Summary:    CleanText(in.Summary, MaxSummaryLength),
		Story:      Story{About: cleanPoints(in.Story.About), GoodFor: cleanPoints(in.Story.GoodFor), RowNoun: CleanText(in.Story.RowNoun, MaxMeaningLength)},
		Checks:     cleanChecks(in.Checks),
		Needs:      cleanNeeds(in.Needs),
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

func cleanChecks(in []ProposedCheck) []ProposedCheck {
	var out []ProposedCheck
	for _, c := range in[:min(len(in), 10)] {
		out = append(out, ProposedCheck{Kind: CleanText(c.Kind, 20), Column: CleanText(c.Column, 200),
			Rule: CleanText(c.Rule, 500), Explain: CleanText(c.Explain, MaxStoryLength)})
	}
	return out
}

func cleanNeeds(in []ProposedNeed) []ProposedNeed {
	var out []ProposedNeed
	for _, n := range in[:min(len(in), 5)] {
		out = append(out, ProposedNeed{What: CleanText(n.What, MaxMeaningLength), Why: CleanText(n.Why, MaxStoryLength),
			Column: CleanText(n.Column, 64), Type: CleanText(n.Type, 10)})
	}
	return out
}

func cleanPoints(in []string) []string {
	var out []string
	for _, point := range in {
		if text := cutAtSentence(CleanText(point, 4*MaxStoryLength), MaxStoryLength); text != "" && len(out) < MaxStoryPoints {
			out = append(out, text)
		}
	}
	return out
}

func cutAtSentence(text string, limit int) string {
	runes := []rune(text)
	if len(runes) <= limit {
		return text
	}
	cut := string(runes[:limit])
	if end := strings.LastIndex(cut, ". "); end > 0 {
		return cut[:end+1]
	}
	if space := strings.LastIndex(cut, " "); space > 0 {
		return cut[:space] + "…"
	}
	return cut
}

func CleanText(v string, limit int) string {
	fields := strings.FieldsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) })
	runes := []rune(strings.Join(fields, " "))
	return strings.TrimSpace(string(runes[:min(limit, len(runes))]))
}

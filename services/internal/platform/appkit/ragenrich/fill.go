package ragenrich

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit"
)

const (
	NoFillNoPassages = "no_passages"
	NoFillBadReply   = "bad_reply"
	NoFillUngrounded = "ungrounded"
	NoFillNoAnswer   = "no_answer"
	NoFillLow        = "below_threshold"
	MaxValueLength   = 500
	maxCitedText     = 160
	maxOutputTokens  = 300
	passagePrefix    = "p"
	fillSystemText   = "You fill one missing field of one record from reference passages. " +
		"Use only the passages. Copy only the value of the field as the passages state it: " +
		"leave out labels such as \"Product name:\" and every other sentence of the passage. " +
		"If no passage states the value for this record, answer {\"value\": null, \"citations\": [], \"confidence\": 0}. " +
		"Otherwise answer {\"value\": \"...\", \"citations\": [\"p1\"], \"confidence\": 0.9}, where citations lists the id of every passage that states the value " +
		"and confidence, from 0 to 1, is how sure you are that the value belongs to this record. Answer with the JSON object only."
)

type FillRequest struct {
	Index         string            `json:"index"`
	Subject       string            `json:"subject"`
	Field         string            `json:"field"`
	Record        map[string]string `json:"record"`
	TopK          int               `json:"topK"`
	MinConfidence float64           `json:"minConfidence"`
	Exclude       *Exclude          `json:"exclude,omitempty"`
}

type Citation struct {
	SourceID  string `json:"sourceId"`
	DatasetID string `json:"datasetId"`
	Offset    int    `json:"offset"`
	Text      string `json:"text"`
}

type FillResult struct {
	Value       *string    `json:"value"`
	Citations   []Citation `json:"citations"`
	Confidence  float64    `json:"confidence"`
	NoFill      string     `json:"noFill,omitempty"`
	Retrieved   int        `json:"retrieved"`
	EmbedTokens int        `json:"embedTokens"`
	TokensIn    int        `json:"tokensIn"`
	TokensOut   int        `json:"tokensOut"`
	CostUSD     float64    `json:"costUsd"`
}

type modelAnswer struct {
	Value      *string  `json:"value"`
	Citations  []string `json:"citations"`
	Confidence float64  `json:"confidence"`
}

func FillGap(ctx context.Context, deps Deps, req app.ChannelRequest) (app.ChannelReply, error) {
	var in FillRequest
	if err := decodeGap(req, &in); err != nil {
		return appkit.FailReply(err), nil
	}
	if err := checkIndex(deps.Stage, in.Index); err != nil || in.Field == "" {
		return appkit.FailReply(fmt.Errorf("fill %q: %w", in.Field, ErrBadRequest)), nil
	}
	query, err := deps.Embedder.Embed(ctx, BuildQueryText(in))
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("embed the record of %s: %w", in.Subject, err)
	}
	passages, err := deps.Vectors.QueryPassages(ctx, in.Index, query.Vector, pickTopK(in.TopK, deps.TopK), Scope{SourceID: in.Subject, Exclude: in.Exclude})
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("retrieve passages for %s: %w", in.Subject, err)
	}
	res := FillResult{Retrieved: len(passages), EmbedTokens: query.Tokens}
	if len(passages) > 0 {
		if err := askModel(ctx, deps, in, passages, &res); err != nil {
			return app.ChannelReply{}, err
		}
	} else {
		res.NoFill = NoFillNoPassages
	}
	res.CostUSD = CostUSD(deps.EmbedModel, res.EmbedTokens, 0) + CostUSD(deps.TextModel, res.TokensIn, res.TokensOut)
	return filledReply(res)
}

func pickTopK(asked, fallback int) int {
	k := asked
	if k <= 0 {
		k = fallback
	}
	if k <= 0 {
		k = DefaultTopK
	}
	return min(k, MaxTopK)
}

func BuildQueryText(in FillRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s of %s", strings.ReplaceAll(in.Field, "_", " "), in.Subject)
	for _, k := range slices.Sorted(maps.Keys(in.Record)) {
		if k != in.Field && in.Record[k] != "" {
			fmt.Fprintf(&b, "\n%s: %s", k, in.Record[k])
		}
	}
	return b.String()
}

func askModel(ctx context.Context, deps Deps, in FillRequest, passages []Passage, res *FillResult) error {
	prompt, err := buildFillPrompt(in, passages)
	if err != nil {
		return err
	}
	out, err := deps.Model.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(deps.TextModel),
		System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: fillSystemText}},
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: prompt}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(maxOutputTokens), Temperature: aws.Float32(0)},
	})
	if err != nil {
		return fmt.Errorf("ask %s for %s: %w", deps.TextModel, in.Subject, err)
	}
	if out.Usage != nil {
		res.TokensIn, res.TokensOut = int(aws.ToInt32(out.Usage.InputTokens)), int(aws.ToInt32(out.Usage.OutputTokens))
	}
	JudgeAnswer(readText(out), in.Subject, passages, in.MinConfidence, res)
	return nil
}

func buildFillPrompt(in FillRequest, passages []Passage) (string, error) {
	type shown struct {
		ID   string `json:"id"`
		Text string `json:"text"`
	}
	list := make([]shown, len(passages))
	for i, p := range passages {
		list[i] = shown{ID: passageID(i), Text: p.Text}
	}
	raw, err := json.Marshal(map[string]any{"field": in.Field, "subject": in.Subject, "record": in.Record, "passages": list})
	if err != nil {
		return "", fmt.Errorf("encode the prompt for %s: %w", in.Subject, err)
	}
	return string(raw), nil
}

func passageID(i int) string { return passagePrefix + strconv.Itoa(i+1) }

func readText(out *bedrockruntime.ConverseOutput) string {
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, c := range msg.Value.Content {
		if t, ok := c.(*types.ContentBlockMemberText); ok {
			b.WriteString(t.Value)
		}
	}
	return b.String()
}

func JudgeAnswer(text, subject string, passages []Passage, minConfidence float64, res *FillResult) {
	ans, ok := parseAnswer(text)
	switch {
	case !ok:
		res.NoFill = NoFillBadReply
		return
	case ans.Value == nil || strings.TrimSpace(*ans.Value) == "":
		res.NoFill = NoFillNoAnswer
		return
	}
	cited, grounded := citePassages(ans.Citations, subject, passages)
	if !grounded {
		res.NoFill = NoFillUngrounded
		return
	}
	res.Confidence = min(max(ans.Confidence, 0), 1)
	res.Citations = cited
	if res.Confidence < minConfidence {
		res.NoFill = NoFillLow
		return
	}
	value := cutText(strings.TrimSpace(*ans.Value), MaxValueLength)
	res.Value = &value
}

func parseAnswer(text string) (modelAnswer, bool) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end < start {
		return modelAnswer{}, false
	}
	var ans modelAnswer
	if err := json.Unmarshal([]byte(text[start:end+1]), &ans); err != nil {
		return modelAnswer{}, false
	}
	return ans, true
}

func citePassages(ids []string, subject string, passages []Passage) ([]Citation, bool) {
	if len(ids) == 0 {
		return nil, false
	}
	out := make([]Citation, 0, len(ids))
	for _, id := range slices.Compact(slices.Sorted(slices.Values(ids))) {
		n, err := strconv.Atoi(strings.TrimPrefix(id, passagePrefix))
		if err != nil || !strings.HasPrefix(id, passagePrefix) || n < 1 || n > len(passages) || passageID(n-1) != id {
			return nil, false
		}
		p := passages[n-1]
		if p.SourceID != subject {
			return nil, false
		}
		out = append(out, Citation{SourceID: p.SourceID, DatasetID: p.DatasetID, Offset: p.Offset, Text: cutText(p.Text, maxCitedText)})
	}
	return out, true
}

func cutText(v string, limit int) string {
	if utf8.RuneCountInString(v) <= limit {
		return v
	}
	return string([]rune(v)[:limit])
}

func filledReply(res FillResult) (app.ChannelReply, error) {
	raw, err := json.Marshal(res)
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("encode fill result: %w", err)
	}
	return app.ChannelReply{Contract: app.Contract, Status: app.StatusFilled, Result: raw}, nil
}

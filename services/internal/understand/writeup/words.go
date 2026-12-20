package writeup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

const wordsTokens = 1500

var wordsRules = []string{"no digits outside placeholders",
	"only drop, keep or reorder the words of the item's text; the only words you may add are these link words: " + linkWordList(),
	"never write these words outside placeholders: rise, rose, fall, fell, grow, grew, drop, up, down, more, most, less, least, faster, slower, higher, highest, lower, lowest, increase, decrease (so not 'make up', 'show up' or 'more than')",
	"never use more words than the item's text",
	"use every placeholder of a fact you cite, once", "keep every keep phrase word for word", "no cause words",
	"one fact per learnt item", "no table or column ids", "no claims about what other businesses do", "plain words",
	"stay within maxWords for the whole section"}

// request is what Bedrock sees: the facts as texts with placeholders, never a number, a row or a key.
type request struct {
	Family   string       `json:"family"`
	RowNoun  string       `json:"rowNoun"`
	Role     string       `json:"role,omitempty"`
	Sections []reqSection `json:"sections"`
	Rules    []string     `json:"rules"`
	Repair   *repair      `json:"repair,omitempty"`
}

type reqSection struct {
	ID       string    `json:"id"`
	MaxWords int       `json:"maxWords"`
	Items    []reqItem `json:"items"`
}

type reqItem struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Text     string   `json:"text"`
	Keep     []string `json:"keep,omitempty"`
	Required []string `json:"required"`
}

type repair struct {
	Reply  reply               `json:"yourReply"`
	Failed map[string][]string `json:"whatFailed"`
}

type replyItem struct {
	Facts []string `json:"facts"`
	Text  string   `json:"text"`
}

type reply map[string][]replyItem

// Usage is what the linking-word calls cost in tokens.
type Usage struct {
	Model string `json:"model"`
	In    int    `json:"in"`
	Out   int    `json:"out"`
	Calls int    `json:"calls"`
}

// linker asks Bedrock for the linking words through the metered client.
type linker struct {
	conv  llm.Converser
	model string
}

func (l linker) ask(ctx context.Context, req request, u *Usage) (reply, error) {
	if l.conv == nil || l.model == "" {
		return nil, errors.New("no words model")
	}
	body, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	out, err := l.conv.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(l.model),
		System:          []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: wordsSystem}},
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: string(body)}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(wordsTokens), Temperature: aws.Float32(0)},
	})
	u.Model, u.Calls = l.model, u.Calls+1
	if out != nil && out.Usage != nil {
		u.In += int(aws.ToInt32(out.Usage.InputTokens))
		u.Out += int(aws.ToInt32(out.Usage.OutputTokens))
	}
	if err != nil {
		return nil, fmt.Errorf("linking words with %s: %w", l.model, err)
	}
	return parseReply(replyText(out))
}

const wordsSystem = "You write the linking words of a short brief about a dataset for its owner. Each item gives a text " +
	"with placeholders such as {f1.s1}; code puts a number phrase in each one. Write each item again in plain, short " +
	"words around the same placeholders. Follow every rule. Answer with JSON only, in the form " +
	`{"analysed": [{"facts": ["a1"], "text": "..."}], "learnt": [{"facts": ["f1"], "text": "..."}], "suggests": [{"facts": ["f4"], "text": "..."}]}.`

func replyText(out *bedrockruntime.ConverseOutput) string {
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok || len(msg.Value.Content) == 0 {
		return ""
	}
	if t, ok := msg.Value.Content[0].(*types.ContentBlockMemberText); ok {
		return t.Value
	}
	return ""
}

// errUnreadable is a reply that is not the JSON asked for; it gets the one repair as a failed check would.
var errUnreadable = errors.New("the words model answered no reply JSON")

func parseReply(text string) (reply, error) {
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return nil, errUnreadable
	}
	var r reply
	if err := json.Unmarshal([]byte(text[start:end+1]), &r); err != nil {
		return nil, fmt.Errorf("%w: %w", errUnreadable, err)
	}
	return r, nil
}

func requestItem(f *Fact) reqItem {
	it := reqItem{ID: f.ID, Kind: f.Kind, Text: f.Template, Keep: f.Keep}
	for _, s := range f.Slots {
		it.Required = append(it.Required, s.Name)
	}
	return it
}

package memo

import (
	"context"
	"encoding/json"
	"log/slog"
	"regexp"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/llm"
)

const (
	WordsModel = "model"
	WordsCEAP  = "ceap"
	maxTokens  = 600
)

var (
	placeholder = regexp.MustCompile(`\{pin:([0-9a-f]{64})\}`)
	anyDigit    = regexp.MustCompile(`\d`)
	jsonObject  = regexp.MustCompile(`(?s)\{.*\}`)
)

// Tag is the placeholder a text holds where the pinned number goes.
func Tag(id string) string { return "{pin:" + id + "}" }

// CheckWords says whether a worded text is safe: no digit outside its placeholders, and every placeholder names a pin of the memo.
func CheckWords(text string, known map[string]bool) bool {
	for _, m := range placeholder.FindAllStringSubmatch(text, -1) {
		if !known[m[1]] {
			return false
		}
	}
	rest := placeholder.ReplaceAllString(text, "")
	return !anyDigit.MatchString(rest) && !strings.Contains(rest, "{pin:")
}

// Fill puts each pinned number, in its display format, in place of its placeholder.
func Fill(text string, numbers []Number) string {
	byPin := map[string]string{}
	for _, n := range numbers {
		byPin[n.Pin] = n.Text
	}
	return placeholder.ReplaceAllStringFunc(text, func(tag string) string {
		if v, ok := byPin[placeholder.FindStringSubmatch(tag)[1]]; ok {
			return v
		}
		return "?"
	})
}

// Words are the two texts the stage model may word: the problem and the one-line summary.
type Words struct {
	Problem string `json:"problem"`
	Summary string `json:"summary"`
}

// AskWords asks the stage model to word CEAP's own texts and keeps them only when both pass CheckWords.
func AskWords(ctx context.Context, conv llm.Converser, model string, draft Words, numbers []Number) (words Words, by string) {
	if conv == nil {
		return draft, WordsCEAP
	}
	out, err := conv.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(model),
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: buildPrompt(draft, numbers)}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(maxTokens), Temperature: aws.Float32(0)},
	})
	if err != nil {
		slog.Warn("memo words fell back", "reason", "call failed", "error", err)
		return draft, WordsCEAP
	}
	var got Words
	if json.Unmarshal([]byte(jsonObject.FindString(replyText(out))), &got) != nil {
		slog.Warn("memo words fell back", "reason", "no JSON in the reply")
		return draft, WordsCEAP
	}
	known := map[string]bool{}
	for _, n := range numbers {
		known[n.Pin] = true
	}
	if got.Problem == "" || got.Summary == "" || !CheckWords(got.Problem, known) || !CheckWords(got.Summary, known) {
		slog.Warn("memo words fell back", "reason", "a digit or an unknown pin", "problem", got.Problem, "summary", got.Summary)
		return draft, WordsCEAP
	}
	return got, WordsModel
}

func buildPrompt(draft Words, numbers []Number) string {
	var b strings.Builder
	b.WriteString("You word one page for a busy leader. Rewrite the two texts below in short, plain sentences.\n")
	b.WriteString("Rules: keep every {pin:<id>} token exactly as written, where its number goes. Write no digits at all. Add no number, no claim and no token of your own.\n")
	b.WriteString("Answer with JSON only: {\"problem\": \"...\", \"summary\": \"...\"}\n\nThe pinned numbers, for meaning only:\n")
	for _, n := range numbers {
		b.WriteString("- " + Tag(n.Pin) + ": " + n.Label + "\n")
	}
	b.WriteString("\nproblem: " + draft.Problem + "\nsummary: " + draft.Summary + "\n")
	return b.String()
}

func replyText(out *bedrockruntime.ConverseOutput) string {
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok || len(msg.Value.Content) == 0 {
		return ""
	}
	text, _ := msg.Value.Content[0].(*types.ContentBlockMemberText)
	if text == nil {
		return ""
	}
	return text.Value
}

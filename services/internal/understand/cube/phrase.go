package cube

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/platform/llm"
)

const (
	maxPhrasedChars = 700
	phraseTokens    = 400
	phraseParallel  = 4
)

// ModelInput is all the model sees of one question: its words, slots and the aggregate numbers of its answer.
type ModelInput struct {
	Role     string             `json:"role"`
	Goal     string             `json:"goal"`
	Question string             `json:"question"`
	Metric   string             `json:"metric"`
	Slots    map[string]string  `json:"slots"`
	Answer   string             `json:"answer"`
	Strength string             `json:"strength"`
	Numbers  map[string]float64 `json:"numbers"`
}

// InputOf is the model input of one asked question; it holds cube aggregates only, never a row.
func InputOf(q Questions, a Asked) ModelInput {
	goal := ""
	if len(q.Goals) > 0 {
		goal = q.Goals[0]
	}
	return ModelInput{Role: q.Role, Goal: goal, Question: a.Question.Text, Metric: a.Question.Metric, Slots: a.Question.Slots,
		Answer: a.Answer.Text, Strength: a.Answer.Strength, Numbers: a.Answer.Numbers}
}

func phrasePrompt(in ModelInput) string {
	body, _ := json.Marshal(in)
	return "You rewrite one question and its answer about a dataset in plain words for the data owner, whose role and goal are given. " +
		"Keep every fact. Use only numbers that appear in the numbers field, written the same way as in the answer. " +
		"Do not add any cause: say \"goes with\" for a link, never \"causes\", \"because\", \"leads to\" or \"drives\". " +
		"Do not write SQL, filters or groups. Short sentences, active voice. " +
		`Answer with JSON only: {"question": "...", "answer": "..."}` + "\n\n" + string(body)
}

type phrased struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// CheckPhrase refuses a phrasing that uses a number outside the answer's numbers, makes a superlative or comparison
// the numbers contradict, states a cause or a strength no test gave, or drops a reading the template answer says, such as "cannot separate". a holds the template words.
func CheckPhrase(question, answer string, a Answer) error {
	if question == "" || answer == "" || len(answer) > maxPhrasedChars {
		return fmt.Errorf("the phrasing is empty or too long")
	}
	for _, t := range []string{question, answer} {
		if err := checkText(t, a); err != nil {
			return err
		}
	}
	for _, k := range keepWords {
		if strings.Contains(strings.ToLower(a.Text), k) && !strings.Contains(strings.ToLower(answer), k) {
			return fmt.Errorf("the phrasing drops %q", k)
		}
	}
	return nil
}

func checkText(t string, a Answer) error {
	if err := Grounded(t, a.Numbers); err != nil {
		return err
	}
	if err := CheckClaims(t, a.Numbers); err != nil {
		return err
	}
	if err := CheckWording(t, a.Strength == StrengthProven); err != nil {
		return err
	}
	if strings.Contains(strings.ToUpper(t), "SELECT ") {
		return fmt.Errorf("the phrasing holds SQL")
	}
	if a.Strength != StrengthProven && overClaim.MatchString(t) {
		return fmt.Errorf("the phrasing claims a strength no test gave: %q", overClaim.FindString(t))
	}
	if doubleSign.MatchString(t) {
		return fmt.Errorf("the phrasing says a fall twice: %q", doubleSign.FindString(t))
	}
	return nil
}

// doubleSign is a fall word before a negative number, such as "drop by -0.7%", which reads as a rise.
var doubleSign = regexp.MustCompile(`(?i)\b(drop|fall|fell|decline|decrease|shrink)\w*\s+(by\s+)?-\d`)

// keepWords are readings and labels a phrasing must keep word for word when the template says them.
var keepWords = []string{"not road speed", "not demand", "goes with", "does not say why", "no change in rides larger than", "cannot separate", "needs a test", "effect unknown"}

var overClaim = regexp.MustCompile(`(?i)\b(significant(ly)?|prove[sn]?|confirm(s|ed)?|clearly)\b`)

// Phrase asks the model to word the top questions in the owner's words; a phrasing that fails the checks keeps the
// template words. A test keeps its template words, and a natural experiment its template question. The model sees
// aggregates only, and no question from a cell under the minimum cell size.
func Phrase(ctx context.Context, conv llm.Converser, model string, q *Questions) {
	if conv == nil || model == "" {
		return
	}
	limit := make(chan struct{}, phraseParallel)
	var wg sync.WaitGroup
	for i := range q.Asked[:min(MaxPhrased, len(q.Asked))] {
		if keepsTemplate(&q.Asked[i]) {
			continue
		}
		wg.Go(func() {
			limit <- struct{}{}
			defer func() { <-limit }()
			phraseOne(ctx, conv, model, *q, &q.Asked[i])
		})
	}
	wg.Wait()
	for i := range q.Asked {
		q.ModelUsed = q.ModelUsed || q.Asked[i].Answer.Phrased
	}
}

// yesNoPart is a part of an answer that names a bare Yes or No value, which reads right only next to its column name.
var yesNoPart = regexp.MustCompile(`(?:: |; )(?:Yes|No) \d`)

// keepsTemplate is an answer a phrasing could turn around: a test, a share of a pair whose two counts read alike, or
// a rate by a Yes or No value that a phrasing can read as "with" or "without".
func keepsTemplate(a *Asked) bool {
	q := &a.Question
	return q.Method == MethodTest || q.Template == "customer.pair.events" || yesNoPart.MatchString(a.Answer.Text)
}

func phraseOne(ctx context.Context, conv llm.Converser, model string, q Questions, a *Asked) {
	reply, err := askModel(ctx, conv, model, phrasePrompt(InputOf(q, *a)))
	if err != nil {
		return
	}
	var p phrased
	start, end := strings.Index(reply, "{"), strings.LastIndex(reply, "}")
	if start < 0 || end <= start || json.Unmarshal([]byte(reply[start:end+1]), &p) != nil {
		return
	}
	p.Question, p.Answer = llm.CleanText(p.Question, maxPhrasedChars), llm.CleanText(p.Answer, maxPhrasedChars)
	if a.Question.Method != MethodAggregate {
		p.Question = a.Question.Text
	}
	if CheckPhrase(p.Question, p.Answer, a.Answer) == nil {
		a.Question.Text, a.Answer.Text, a.Answer.Phrased = p.Question, p.Answer, true
	}
}

func askModel(ctx context.Context, conv llm.Converser, model, prompt string) (string, error) {
	out, err := conv.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(model),
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: prompt}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(phraseTokens), Temperature: aws.Float32(0)},
	})
	if err != nil {
		return "", fmt.Errorf("phrase a question with %s: %w", model, err)
	}
	msg, ok := out.Output.(*types.ConverseOutputMemberMessage)
	if !ok || len(msg.Value.Content) == 0 {
		return "", nil
	}
	text, _ := msg.Value.Content[0].(*types.ContentBlockMemberText)
	if text == nil {
		return "", nil
	}
	return text.Value, nil
}

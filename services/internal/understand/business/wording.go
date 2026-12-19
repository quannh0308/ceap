package business

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
	"github.com/quannh0308/ceap/services/internal/understand/story"
)

const (
	EmbeddingModel = "amazon.titan-embed-text-v2:0"
	GroundPassages = 6
	MaxWorded      = 240
)

var glossary = []string{
	"A gap is one thing that is missing or wrong on one subject; CEAP closes gaps with the cheapest action that works.",
	"A program finds gaps with SQL and acts on them: ask, auto-fill, enrich, fix, hold or route, with a holdout that CEAP leaves alone.",
	"A contradiction is two dates in the unusual order; a repeat is a value in more than one row; skew means few values hold most rows.",
	"A relation is a score or a number of days that moves with another column; a segment groups people by recency, frequency and spend.",
	"Review targeting lists items with no review and the people who own them, ranked by need, recency and past reviews.",
}

type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
}

// Worder words mined questions in plain language, grounded by retrieval.
type Worder struct {
	Embed    Embedder
	Converse llm.Converser
	Model    string
}

func (t Table) notes() Notes {
	if t.Notes == nil {
		return Notes{}
	}
	return *t.Notes
}

func describeColumn(t Table, c dataset.ColumnProfile) string {
	n := t.notes()
	parts := []string{fmt.Sprintf("Column %s of %s: type %s, %d distinct values", c.Name, t.Dataset, c.Type, c.DistinctCount)}
	if m := n.Meaning[c.Name]; m != "" {
		parts = append(parts, "role "+m)
	}
	if isKey(t, c.Name) {
		parts = append(parts, "part of the key")
	}
	if !slices.Contains(n.PII, c.Name) && !c.Masked && len(c.TopValues) > 0 {
		parts = append(parts, "most common "+clip(c.TopValues[0].Value))
	}
	return strings.Join(parts, ", ") + "."
}

func BuildPassages(g Group) []string {
	out := slices.Clone(glossary)
	for _, t := range g.Tables {
		if about := t.notes().About; about != "" {
			out = append(out, fmt.Sprintf("Dataset %s: %s", t.Dataset, about))
		}
		for ic := range t.Columns {
			out = append(out, describeColumn(t, t.Columns[ic]))
		}
	}
	return out
}

func cosine(a, b []float32) float64 {
	var dot, na, nb float64
	for i := range min(len(a), len(b)) {
		dot, na, nb = dot+float64(a[i]*b[i]), na+float64(a[i]*a[i]), nb+float64(b[i]*b[i])
	}
	return dot / math.Max(math.Sqrt(na*nb), 1e-9)
}

func embedAll(ctx context.Context, e Embedder, texts []string) ([][]float32, error) {
	out, errs := make([][]float32, len(texts)), make([]error, len(texts))
	var wg sync.WaitGroup
	limit := make(chan struct{}, 8)
	for i, t := range texts {
		wg.Go(func() {
			limit <- struct{}{}
			out[i], errs[i] = e.Embed(ctx, t)
			<-limit
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("embed passages: %w", err)
		}
	}
	return out, nil
}

func Retrieve(passages []string, vectors [][]float32, query []float32, k int) []string {
	idx := make([]int, len(passages))
	for i := range idx {
		idx[i] = i
	}
	slices.SortStableFunc(idx, func(a, b int) int {
		return -cmpFloat(cosine(vectors[a], query), cosine(vectors[b], query))
	})
	out := make([]string, 0, k)
	for _, i := range idx[:min(k, len(idx))] {
		out = append(out, passages[i])
	}
	return out
}

func cmpFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func factText(f *Fact) string {
	b, _ := json.Marshal(map[string]any{"question": f.Question, "finding": f.Finding, "chart": f.Chart, "columns": f.Columns})
	return string(b)
}

func IsWordingGrounded(text string, f *Fact) bool {
	facts := factText(f)
	return text != "" && story.IsGrounded(text, story.CollectNumbers(facts)) && story.IsQuoteGrounded(text, story.CollectValues(facts)) && keepsANumber(text, f.Question)
}

func keepsANumber(text, question string) bool {
	asked := story.CollectNumbers(dropIdentifiers(question))
	if len(asked) == 0 {
		return true
	}
	for n := range story.CollectNumbers(dropIdentifiers(text)) {
		if asked[n] {
			return true
		}
	}
	return false
}

func buildWordingPrompt(f *Fact, grounding []string) string {
	return "Rewrite this question about a business dataset as one plain, short question a business owner would ask. " +
		"Keep the most telling number of the question, and use only numbers and quoted values that appear in the fact. Then propose one drill-down: a SQL condition on the columns " +
		"of the context (filter) and one column to group the matching rows by (group_by). " +
		`Answer with JSON only: {"question": "...", "filter": "...", "group_by": "..."}` + "\n\nContext:\n- " +
		strings.Join(grounding, "\n- ") + "\n\nFact: " + factText(f)
}

type wording struct {
	Question string `json:"question"`
	Filter   string `json:"filter"`
	GroupBy  string `json:"group_by"`
}

func parseWording(text string) wording {
	var w wording
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start || json.Unmarshal([]byte(text[start:end+1]), &w) != nil {
		return wording{Question: text}
	}
	return w
}

func (w Worder) askModel(ctx context.Context, prompt string) (string, error) {
	out, err := w.Converse.Converse(ctx, &bedrockruntime.ConverseInput{
		ModelId:         aws.String(w.Model),
		Messages:        []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: prompt}}}},
		InferenceConfig: &types.InferenceConfiguration{MaxTokens: aws.Int32(120), Temperature: aws.Float32(0)},
	})
	if err != nil {
		return "", fmt.Errorf("word question with %s: %w", w.Model, err)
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

func (w Worder) wordOne(ctx context.Context, g Group, f *Fact, passages []string, vectors [][]float32) error {
	query, err := w.Embed.Embed(ctx, f.Question+" "+f.Finding)
	if err != nil {
		return fmt.Errorf("embed question: %w", err)
	}
	reply, err := w.askModel(ctx, buildWordingPrompt(f, Retrieve(passages, vectors, query, GroundPassages)))
	if err != nil {
		return err
	}
	out := parseWording(reply)
	if text := llm.CleanText(strings.Trim(strings.TrimSpace(out.Question), `"`), MaxWorded); IsWordingGrounded(text, f) && KeepsMeaning(text, g, f) {
		f.Worded = text
	}
	f.Drill = ProposeDrill(g, f, out.Filter, out.GroupBy)
	return nil
}

func (w Worder) WordQuestions(ctx context.Context, g Group, facts []Fact) error {
	passages := BuildPassages(g)
	vectors, err := embedAll(ctx, w.Embed, passages)
	if err != nil {
		return err
	}
	errs := make([]error, len(facts))
	var wg sync.WaitGroup
	for i := range facts {
		wg.Go(func() { errs[i] = w.wordOne(ctx, g, &facts[i], passages, vectors) })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return fmt.Errorf("word questions of %s: %w", g.Main, err)
		}
	}
	return nil
}

func ApplyWords(g Group, facts []Fact) {
	for ip := range g.Packs {
		for column, codes := range g.Packs[ip].Words {
			for i := range facts {
				if slices.ContainsFunc(facts[i].Columns, func(c string) bool { return packs.Plain(c) == column }) {
					nameRows(&facts[i], codes, g.Packs[ip].Noun(g.Table(facts[i].Dataset).names()))
					replaceCodes(&facts[i], codes)
				}
			}
		}
	}
}

func replaceCodes(f *Fact, codes map[string]string) {
	for _, code := range slices.Sorted(maps.Keys(codes)) {
		f.Question = strings.ReplaceAll(f.Question, code, codes[code])
		f.Finding = strings.ReplaceAll(f.Finding, code, codes[code])
		for i := range f.Chart {
			f.Chart[i].Label = strings.ReplaceAll(f.Chart[i].Label, code, codes[code])
		}
	}
}

var flagGroup = regexp.MustCompile(` for [^"]+ "([^"]+)": `)

func nameRows(f *Fact, codes map[string]string, noun string) {
	m := flagGroup.FindStringSubmatch(f.Finding)
	if m == nil || noun == "" || codes[m[1]] == "" {
		return
	}
	f.Finding = strings.Replace(f.Finding, m[0], " for "+codes[m[1]]+"s: ", 1)
}

// rowsWord is what a table's rows are in plain words, such as "taxi rides", so a finding names no table id.
func rowsWord(t Table) string {
	if t.Notes == nil || t.Notes.RowNoun == "" || t.Notes.RowNoun == "row" {
		return "rows"
	}
	n := t.Notes.RowNoun
	switch {
	case strings.HasSuffix(n, "s"), strings.HasSuffix(n, "x"), strings.HasSuffix(n, "ch"), strings.HasSuffix(n, "sh"):
		return n + "es"
	case strings.HasSuffix(n, "y") && len(n) > 1 && !strings.ContainsAny(n[len(n)-2:len(n)-1], "aeiou"):
		return n[:len(n)-1] + "ies"
	}
	return n + "s"
}

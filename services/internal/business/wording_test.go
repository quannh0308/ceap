package business

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/dataset"
)

type wordEmbedder struct{ fail bool }

func (w wordEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	if w.fail {
		return nil, errors.New("down")
	}
	v := make([]float32, 4)
	for i, k := range []string{"score", "status", "product", "gap"} {
		if strings.Contains(strings.ToLower(text), k) {
			v[i] = 1
		}
	}
	return v, nil
}

type fakeConverse struct {
	mu      sync.Mutex
	reply   string
	prompts []string
}

func (f *fakeConverse) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prompts = append(f.prompts, in.Messages[0].Content[0].(*types.ContentBlockMemberText).Value)
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: types.Message{Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: f.reply}}}}}, nil
}

func wordFact() Fact {
	return Fact{Kind: "relation", Question: `Why is score 2.5x higher when status is "late"?`, Finding: "Average score is 0.2 for status \"late\" (300 rows).", Chart: []Bar{{Label: "late", Value: 0.2}}}
}

func TestWordQuestionsKeepsOnlyGroundedText(t *testing.T) {
	cases := map[string]struct{ reply, want string }{
		"grounded":        {`Why do "late" orders score 2.5x higher?`, `Why do "late" orders score 2.5x higher?`},
		"new number":      {"Why do 40% of late orders score higher?", ""},
		"new value":       {`Why do "early" orders score higher?`, ""},
		"empty":           {"", ""},
		"lost its number": {"Why is the late score higher?", ""},
		"quotes trimmed":  {`"Why is the late score 2.5x higher?"`, "Why is the late score 2.5x higher?"},
	}
	for name, c := range cases {
		conv := &fakeConverse{reply: c.reply}
		facts := []Fact{wordFact()}
		w := Worder{Embed: wordEmbedder{}, Converse: conv, Model: "m"}
		if err := w.WordQuestions(t.Context(), reviewGroup(), facts); err != nil {
			t.Fatal(err)
		}
		if facts[0].Worded != c.want {
			t.Errorf("%s: worded = %q, want %q", name, facts[0].Worded, c.want)
		}
	}
}

func TestWordingPromptCarriesRetrievedContextWithoutPersonalValues(t *testing.T) {
	g := reviewGroup()
	g.Tables[0].Notes = &Notes{PII: []string{"customer_id"}, About: "Orders."}
	g.Tables[0].Columns[3].TopValues = []dataset.TopValue{{Value: "secret-person", Count: 3}}
	for _, p := range BuildPassages(g) {
		if strings.Contains(p, "secret-person") {
			t.Fatalf("personal value in passage %s", p)
		}
	}
	conv := &fakeConverse{reply: "x"}
	facts := []Fact{wordFact()}
	_ = Worder{Embed: wordEmbedder{}, Converse: conv, Model: "m"}.WordQuestions(t.Context(), g, facts)
	if len(conv.prompts) != 1 || !strings.Contains(conv.prompts[0], "Column status of orders") {
		t.Fatalf("prompt = %v", conv.prompts)
	}
}

func TestRetrieveRanksBySimilarity(t *testing.T) {
	got := Retrieve([]string{"a", "b", "c"}, [][]float32{{0, 1}, {1, 0}, {1, 1}}, []float32{1, 0}, 2)
	if strings.Join(got, "") != "bc" {
		t.Fatalf("retrieved %v", got)
	}
}

func TestWordingProposesADrillOnlyWhenTheValidatorAccepts(t *testing.T) {
	cases := map[string]struct {
		reply string
		want  bool
	}{
		"valid":       {`{"question": "Why?", "filter": "status <> 'delivered'", "group_by": "status"}`, true},
		"two queries": {`{"question": "Why?", "filter": "1=1; SELECT 2", "group_by": "status"}`, false},
		"bad group":   {`{"question": "Why?", "filter": "status = 'x'", "group_by": "nope"}`, false},
		"personal":    {`{"question": "Why?", "filter": "status = 'x'", "group_by": "customer_id"}`, false},
		"person":      {`{"question": "Why?", "filter": "status = 'x'", "group_by": "person_id"}`, false},
		"no json":     {`Why?`, false},
		"no function": {`{"question": "Why?", "filter": "sleep(5) = 1", "group_by": "status"}`, false},
	}
	for name, c := range cases {
		f := []Fact{wordFact()}
		f[0].Dataset = "orders"
		g := reviewGroup()
		g.Tables[0].Notes = &Notes{PII: []string{"customer_id"}}
		w := Worder{Embed: wordEmbedder{}, Converse: &fakeConverse{reply: c.reply}, Model: "m"}
		if err := w.WordQuestions(t.Context(), g, f); err != nil {
			t.Fatal(err)
		}
		if got := f[0].Drill != nil; got != c.want {
			t.Errorf("%s: drill = %+v", name, f[0].Drill)
		}
		if c.want && !strings.Contains(f[0].Drill.SQL, `"ds_orders" WHERE _dataset_version = 1) a WHERE status <> 'delivered'`) {
			t.Errorf("%s: sql = %s", name, f[0].Drill.SQL)
		}
	}
}

func TestWordQuestionsReportsEmbeddingFailure(t *testing.T) {
	w := Worder{Embed: wordEmbedder{fail: true}, Converse: &fakeConverse{}, Model: "m"}
	if err := w.WordQuestions(t.Context(), reviewGroup(), []Fact{wordFact()}); err == nil {
		t.Fatal("want error")
	}
}

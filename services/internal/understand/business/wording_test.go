package business

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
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
	return Fact{Kind: "relation", Dataset: "orders", Columns: []string{"score", "status"}, Question: `Why is score 2.5x higher when status is "late"?`, Finding: "Average score is 0.2 for status \"late\" (300 rows).", Chart: []Bar{{Label: "late", Value: 0.2}}}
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

func priceGroup() Group {
	return Group{Main: "sales", Tables: []Table{{Dataset: "sales_2010", Version: 1, Key: []string{"invoice"}, Columns: []dataset.ColumnProfile{
		{Name: "invoice"}, {Name: "unit_price", Type: "double"}, {Name: "quantity", Type: "bigint"}, {Name: "customer_id"},
	}, Notes: &Notes{Meaning: map[string]string{"unit_price": "amount of money"}}}}}
}

func TestKeepsMeaningRejectsColumnsTheFactDoesNotHold(t *testing.T) {
	f := &Fact{Kind: "outlier", Dataset: "sales_2010", Columns: []string{"unit_price"},
		Question: "Why is the top unit price 900 times the median?", Finding: "The largest unit price is 900 times the median (120 rows)."}
	cases := map[string]bool{
		"Why is the highest price 900 times the usual one?":       true,
		"Why do some items cost 900 times the median amount?":     true,
		"Why is the largest quantity 900 times the median?":       false,
		"Why do customer ids repeat 900 times?":                   false,
		"Why is the top unit price 900 times the median in 2010?": true,
	}
	for text, want := range cases {
		if got := KeepsMeaning(text, priceGroup(), f); got != want {
			t.Errorf("%q: kept = %v, want %v", text, got, want)
		}
	}
}

func TestNumbersInsideIdentifiersAreNotKeptNumbers(t *testing.T) {
	if keepsANumber("What stands out in sales_2010?", "Why are 2010 prices high?") {
		t.Fatal("a number inside a table name must not count")
	}
	if !keepsANumber("Why are 2010 prices so high in sales_2010?", "Why are 2010 prices high?") {
		t.Fatal("a plain number must count")
	}
}

func TestFactsSeparateThousandsAndKeepSmallSharesApart(t *testing.T) {
	got := SeparateCounts([]Fact{{Finding: "fin_trans has 9269 rows by date on 1998-06-30; the median day has 1043.", Question: "Why in 1998, with 12345 rows (x)?"}})
	if got[0].Finding != "fin_trans has 9,269 rows by date on 1998-06-30; the median day has 1,043." || got[0].Question != "Why in 1998, with 12,345 rows (x)?" {
		t.Fatalf("got %+v", got[0])
	}
	if a, b := comparedPercents(0.000141, 0.0000119); a != "0.014%" || b != "0.001%" {
		t.Fatalf("compared %s %s", a, b)
	}
	if a, b := comparedPercents(0.00003, 0.0000025); a != "0.003%" || b != "under 0.001%" {
		t.Fatalf("compared %s %s", a, b)
	}
	if percent(0.00093) != "under 0.1%" || percent(0.99996) != "99.9%" {
		t.Fatalf("percent %s %s", percent(0.00093), percent(0.99996))
	}
}

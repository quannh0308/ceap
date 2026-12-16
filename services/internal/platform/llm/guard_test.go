package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
)

type recordingBedrock struct{ inputs []string }

func (r *recordingBedrock) Converse(_ context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	r.inputs = append(r.inputs, strings.Join(collectConverseText(in), "\n"))
	return &bedrockruntime.ConverseOutput{}, nil
}

func (r *recordingBedrock) InvokeModel(_ context.Context, in *bedrockruntime.InvokeModelInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.InvokeModelOutput, error) {
	r.inputs = append(r.inputs, string(in.Body))
	return &bedrockruntime.InvokeModelOutput{}, nil
}

type callerShape struct {
	name string
	call func(g *GuardedClient, value string) error
}

func userText(text string) []types.Message {
	return []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{&types.ContentBlockMemberText{Value: text}}}}
}

var callerShapes = []callerShape{
	{"proposer labeler", func(g *GuardedClient, v string) error {
		_, err := g.Converse(context.Background(), &bedrockruntime.ConverseInput{
			System: []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: "Label the columns."}}, Messages: userText(`{"rows":[["` + v + `"]]}`),
		})
		return err
	}},
	{"role tagger and wording", func(g *GuardedClient, v string) error {
		_, err := g.Converse(context.Background(), &bedrockruntime.ConverseInput{
			System: []types.SystemContentBlock{&types.SystemContentBlockMemberText{Value: "Top value: " + v}},
		})
		return err
	}},
	{"drafter", func(g *GuardedClient, v string) error {
		_, err := g.Converse(context.Background(), &bedrockruntime.ConverseInput{Messages: userText("Draft a program for " + v)})
		return err
	}},
	{"agent tool result", func(g *GuardedClient, v string) error {
		result := &types.ContentBlockMemberToolResult{Value: types.ToolResultBlock{ToolUseId: aws.String("t1"), Content: []types.ToolResultContentBlock{
			&types.ToolResultContentBlockMemberJson{Value: document.NewLazyDocument(map[string]any{"rows": []any{map[string]any{"contact": v}}})},
		}}}
		_, err := g.Converse(context.Background(), &bedrockruntime.ConverseInput{Messages: []types.Message{{Role: types.ConversationRoleUser, Content: []types.ContentBlock{result}}}})
		return err
	}},
	{"agent tool use", func(g *GuardedClient, v string) error {
		use := &types.ContentBlockMemberToolUse{Value: types.ToolUseBlock{Name: aws.String("query"), ToolUseId: aws.String("t1"), Input: document.NewLazyDocument(map[string]any{"where": v})}}
		_, err := g.Converse(context.Background(), &bedrockruntime.ConverseInput{Messages: []types.Message{{Role: types.ConversationRoleAssistant, Content: []types.ContentBlock{use}}}})
		return err
	}},
	{"rag-enrich embeddings", func(g *GuardedClient, v string) error {
		body, err := json.Marshal(map[string]string{"inputText": "product " + v})
		if err != nil {
			return err
		}
		_, err = g.InvokeModel(context.Background(), &bedrockruntime.InvokeModelInput{ModelId: aws.String("titan"), Body: body})
		return err
	}},
}

func readSeeds(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("../../../../packs/testdata/personal-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Detect []struct {
			Column string   `json:"column"`
			Values []string `json:"values"`
			Kind   string   `json:"kind"`
		} `json:"detect"`
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	var seeds []string
	for _, c := range cases.Detect {
		switch c.Kind {
		case "phone", "citizen_id", "card_number", "email":
			seeds = append(seeds, c.Values...)
		case "account_number":
			if c.Column == "iban" {
				seeds = append(seeds, c.Values...)
			}
		}
	}
	return append(seeds, "success+0@simulator.amazonses.com", "+84 912 345 678", "4111-1111-1111-1111")
}

func TestGuardBlocksEverySeededValueForEveryCaller(t *testing.T) {
	seeds := readSeeds(t)
	for _, shape := range callerShapes {
		fake := &recordingBedrock{}
		logs := &bytes.Buffer{}
		g := NewGuardedClient(fake, shape.name, slog.New(slog.NewJSONHandler(logs, nil)))
		for _, v := range seeds {
			if err := shape.call(g, v); !errors.Is(err, ErrPersonal) {
				t.Errorf("%s let %q through: %v", shape.name, v, err)
			}
		}
		assertNoSeeds(t, shape.name, fake.inputs, seeds)
		if !strings.Contains(logs.String(), `"msg":"prompt_blocked","caller":"`+shape.name+`"`) {
			t.Errorf("%s: no prompt_blocked record: %s", shape.name, logs)
		}
	}
}

func assertNoSeeds(t *testing.T, caller string, inputs, seeds []string) {
	t.Helper()
	for _, input := range inputs {
		for _, v := range seeds {
			if strings.Contains(input, v) {
				t.Errorf("%s: model input holds %q", caller, v)
			}
		}
	}
}

func TestGuardPassesRealDatasetText(t *testing.T) {
	fake := &recordingBedrock{}
	g := NewGuardedClient(fake, "test", slog.New(slog.DiscardHandler))
	files := []string{"online_retail.csv", "olist_orders.csv", "paysim.csv", "taxi_trips.csv", "retail_catalog.csv"}
	for _, name := range files {
		f, err := os.Open("../../../../fixtures/" + name)
		if err != nil {
			t.Fatal(err)
		}
		scanner := bufio.NewScanner(f)
		for n := 0; n < 400 && scanner.Scan(); n++ {
			line := scanner.Text()
			if err := callerShapes[0].call(g, line); err != nil {
				t.Errorf("%s line %d blocked: %q", name, n+1, line)
			}
			if err := callerShapes[5].call(g, line); err != nil {
				t.Errorf("%s line %d blocked as an embedding: %q", name, n+1, line)
			}
		}
		_ = f.Close()
	}
	if len(fake.inputs) == 0 {
		t.Fatal("nothing reached the model")
	}
}

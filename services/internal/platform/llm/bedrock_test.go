package llm

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/document"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/google/go-cmp/cmp"
)

type reply struct {
	out  *bedrockruntime.ConverseOutput
	err  error
	hang bool
}

type fakeConverser struct {
	replies []reply
	inputs  []*bedrockruntime.ConverseInput
}

func (f *fakeConverser) Converse(ctx context.Context, in *bedrockruntime.ConverseInput, _ ...func(*bedrockruntime.Options)) (*bedrockruntime.ConverseOutput, error) {
	f.inputs = append(f.inputs, in)
	r := f.replies[0]
	f.replies = f.replies[1:]
	if r.hang {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return r.out, r.err
}

func toolOutput(name string, input any) *bedrockruntime.ConverseOutput {
	return &bedrockruntime.ConverseOutput{Output: &types.ConverseOutputMemberMessage{Value: types.Message{
		Role: types.ConversationRoleAssistant,
		Content: []types.ContentBlock{
			&types.ContentBlockMemberText{Value: "thinking"},
			&types.ContentBlockMemberToolUse{Value: types.ToolUseBlock{Name: aws.String(name), Input: document.NewLazyDocument(input)}},
		},
	}}}
}

var goodLabels = map[string]any{
	"entityKey":  []string{"stock_code", "ghost"},
	"timeColumn": "invoice_date",
	"piiColumns": []string{"customer_id", "ghost"},
	"meanings":   map[string]string{"stock_code": "product\ncode", "ghost": "unknown", "price": strings.Repeat("p", 80)},
	"reasons":    []string{"stock_code repeats per product", "", "b", "c", "d", "e", "f"},
}

var retailPrompt = Prompt{System: "s", User: "u", Columns: []string{"stock_code", "invoice_date", "customer_id", "price"}}

func newTestLabeler(f *fakeConverser) *BedrockLabeler {
	b := NewBedrockLabeler(f, "model-x")
	b.wait = func(context.Context, time.Duration) error { return nil }
	return b
}

func TestLabelSchemaCleansGoodOutput(t *testing.T) {
	fake := &fakeConverser{replies: []reply{{out: toolOutput(SchemaToolName, goodLabels)}}}
	got, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if err != nil {
		t.Fatal(err)
	}
	want := SchemaLabels{
		EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", PIIColumns: []string{"customer_id"},
		Meanings: map[string]string{"stock_code": "product code", "price": strings.Repeat("p", 60)},
		Reasons:  []string{"stock_code repeats per product", "b", "c", "d"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("labels (-want +got):\n%s", diff)
	}
	in := fake.inputs[0]
	if aws.ToString(in.ModelId) != "model-x" || aws.ToFloat32(in.InferenceConfig.Temperature) != 0 {
		t.Fatalf("input = %+v", in)
	}
	choice := in.ToolConfig.ToolChoice.(*types.ToolChoiceMemberTool)
	if aws.ToString(choice.Value.Name) != SchemaToolName {
		t.Fatalf("tool choice = %+v", choice)
	}
}

func TestLabelSchemaDropsAnUnknownTimeColumn(t *testing.T) {
	fake := &fakeConverser{replies: []reply{{out: toolOutput(SchemaToolName, map[string]any{"timeColumn": "ghost"})}}}
	got, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if err != nil || got.TimeColumn != "" || len(got.Meanings) != 0 {
		t.Fatalf("labels = %+v, err = %v", got, err)
	}
}

func TestLabelSchemaRetriesThrottlingOnce(t *testing.T) {
	throttled := &types.ThrottlingException{Message: aws.String("slow down")}
	fake := &fakeConverser{replies: []reply{{err: throttled}, {out: toolOutput(SchemaToolName, goodLabels)}}}
	if _, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt); err != nil {
		t.Fatal(err)
	}
	fake = &fakeConverser{replies: []reply{{err: throttled}, {err: throttled}}}
	_, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if !errors.Is(err, ErrLabelFailed) || len(fake.inputs) != 2 {
		t.Fatalf("err = %v after %d calls", err, len(fake.inputs))
	}
}

func TestLabelSchemaFailures(t *testing.T) {
	tests := []struct {
		name  string
		reply reply
		want  error
	}{
		{"bad json", reply{out: toolOutput(SchemaToolName, "not an object")}, ErrBadOutput},
		{"wrong tool", reply{out: toolOutput("other", goodLabels)}, ErrBadOutput},
		{"no message", reply{out: &bedrockruntime.ConverseOutput{}}, ErrBadOutput},
		{"service error", reply{err: errors.New("boom")}, ErrLabelFailed},
		{"timeout", reply{hang: true}, context.DeadlineExceeded},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newTestLabeler(&fakeConverser{replies: []reply{tt.reply}})
			b.timeout = 10 * time.Millisecond
			if _, err := b.LabelSchema(context.Background(), retailPrompt); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestNewBedrockLabelerUsesTheLabelTimeout(t *testing.T) {
	b := NewBedrockLabeler(&fakeConverser{}, "m")
	if b.timeout != LabelTimeout {
		t.Fatalf("timeout = %v", b.timeout)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := b.wait(ctx, time.Hour); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait err = %v", err)
	}
	if err := b.wait(context.Background(), time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

func TestLabelSchemaKeepsALongReasonInFull(t *testing.T) {
	long := strings.TrimSpace(strings.Repeat("stock_code repeats once per product line of an invoice. ", 12))
	fake := &fakeConverser{replies: []reply{{out: toolOutput(SchemaToolName, map[string]any{"reasons": []string{long}})}}}
	got, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if err != nil || len(got.Reasons) != 1 || got.Reasons[0] != long {
		t.Fatalf("reasons = %q, err = %v", got.Reasons, err)
	}
}

func TestLabelSchemaKeepsTheSummary(t *testing.T) {
	fake := &fakeConverser{replies: []reply{{out: toolOutput(SchemaToolName, map[string]any{"summary": "Sales lines\nof a shop."})}}}
	got, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if err != nil || got.Summary != "Sales lines of a shop." {
		t.Fatalf("summary = %q, err = %v", got.Summary, err)
	}
}

func TestLabelSchemaKeepsAShortStory(t *testing.T) {
	story := map[string]any{"about": []string{"One", "", "Two", "Three", "Four"}, "goodFor": []string{"Filling descriptions"}, "rowNoun": "product line"}
	fake := &fakeConverser{replies: []reply{{out: toolOutput(SchemaToolName, map[string]any{"story": story})}}}
	got, err := newTestLabeler(fake).LabelSchema(context.Background(), retailPrompt)
	if err != nil || len(got.Story.About) != MaxStoryPoints || got.Story.About[1] != "Two" || got.Story.GoodFor[0] != "Filling descriptions" || got.Story.RowNoun != "product line" {
		t.Fatalf("story = %+v, err = %v", got.Story, err)
	}
}

func TestCutAtSentence(t *testing.T) {
	tests := map[string]string{
		"short":                        "short",
		"One two. Three four five six": "One two.",
		"one two three four five six":  "one two…",
		"abcdefghijklmnop":             "abcdefghij",
	}
	for in, want := range tests {
		if got := cutAtSentence(in, 10); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestAZoneIDIsNeverPersonalData(t *testing.T) {
	out := cleanLabels(SchemaLabels{PIIColumns: []string{"pu_location_id", "DOLocationID", "rider_email"}}, []string{"pu_location_id", "DOLocationID", "rider_email"})
	if diff := cmp.Diff([]string{"rider_email"}, out.PIIColumns); diff != "" {
		t.Fatalf("pii (-want +got):\n%s", diff)
	}
}

package program

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/programs"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
)

type fakeSampler struct {
	sample dataset.Sample
	err    error
}

func (f fakeSampler) SampleRows(context.Context, dataset.Dataset, int) (dataset.Sample, error) {
	return f.sample, f.err
}

type fakeDrafter struct {
	replies []string
	err     error
	prompts []llm.Prompt
}

func (f *fakeDrafter) DraftSpec(_ context.Context, p llm.Prompt) (llm.DraftReply, error) {
	f.prompts = append(f.prompts, p)
	if f.err != nil {
		return llm.DraftReply{}, f.err
	}
	text := f.replies[0]
	f.replies = f.replies[1:]
	return llm.DraftReply{Text: text}, nil
}

const plantedEmail = "alice.smith@example.com"

func draftReader(key ...string) DatasetReader {
	d := confirmedRetail()
	if len(key) > 0 {
		d.Schema.EntityKey = key
	}
	cols := retailColumns()
	for i := range cols {
		cols[i].DistinctCount = 3000
	}
	sample := dataset.Sample{
		Columns: []string{"stock_code", "description", "invoice_date", "customer_id"},
		Rows: [][]string{
			{"85123A", plantedEmail, "2010-12-01 08:26:00", "17850.0"},
			{"71053", "WHITE METAL LANTERN", "2010-12-01 08:26:00", "17850.0"},
		},
	}
	return DatasetReader{Repo: &fakeRepo{versions: []dataset.Dataset{d}}, Profiles: &fakeProfiles{columns: cols}, Sampler: fakeSampler{sample: sample}}
}

func reply(spec, sql string) string {
	return "Here it is.\n```yaml\n" + spec + "```\n\n```sql\n" + sql + "\n```\n"
}

func draftFor(ds DatasetReader, d Drafter, req DraftRequest) (Draft, error) {
	req.DatasetID = "online_retail"
	return DraftProgram(context.Background(), req, ds, d, programs.Templates)
}

func TestDraftFromTemplateFillsTheEntityKey(t *testing.T) {
	d := &fakeDrafter{}
	draft, err := draftFor(draftReader("stock_code"), d, DraftRequest{Template: "catalog-fill"})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Problems) > 0 || len(draft.Warnings) != 0 || len(d.prompts) > 0 {
		t.Fatalf("problems %v, warnings %v, llm calls %d", draft.Problems, draft.Warnings, len(d.prompts))
	}
	if !strings.Contains(draft.SpecYAML, "subject: stock_code\n") || !strings.Contains(draft.SpecYAML, "dataset: online_retail\n") {
		t.Fatalf("spec:\n%s", draft.SpecYAML)
	}
	if strings.Contains(draft.GapsSQL, SubjectPlaceholder) || !strings.Contains(draft.GapsSQL, "stock_code AS subject") {
		t.Fatalf("sql:\n%s", draft.GapsSQL)
	}
}

func TestDraftFromTemplateNeedsAOneColumnKey(t *testing.T) {
	draft, err := draftFor(draftReader("stock_code", "invoice_date"), &fakeDrafter{}, DraftRequest{Template: "catalog-fill"})
	if err != nil {
		t.Fatal(err)
	}
	want := []Problem{{"subject", "the entity key has 2 columns (stock_code, invoice_date); a subject is one column, so pick one"}}
	if diff := cmp.Diff(want, draft.Problems); diff != "" {
		t.Fatalf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestDraftRejectsBadRequests(t *testing.T) {
	tests := []struct {
		name  string
		req   DraftRequest
		field string
	}{
		{"neither", DraftRequest{}, "template"},
		{"both", DraftRequest{Template: "catalog-fill", Goal: "x"}, "template"},
		{"bad template name", DraftRequest{Template: "../etc"}, "template"},
		{"unknown template", DraftRequest{Template: "no-such-program"}, "template"},
		{"long goal", DraftRequest{Goal: strings.Repeat("a", MaxGoalLength+1)}, "goal"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := draftFor(draftReader(), &fakeDrafter{}, tt.req)
			var field *dataset.FieldError
			if !errors.As(err, &field) || field.Field != tt.field {
				t.Fatalf("err = %v, want a problem at %s", err, tt.field)
			}
		})
	}
}

func TestDraftFromGoalSendsOnlyMaskedData(t *testing.T) {
	d := &fakeDrafter{replies: []string{reply(strings.Replace(catalogFillYAML, "online_retail", "other", 1), validGapsSQL)}}
	draft, err := draftFor(draftReader(), d, DraftRequest{Goal: "every product should have a description"})
	if err != nil {
		t.Fatal(err)
	}
	if len(draft.Problems) > 0 || !strings.Contains(draft.SpecYAML, "dataset: online_retail\n") || draft.GapsSQL != validGapsSQL+"\n" {
		t.Fatalf("draft = %+v", draft)
	}
	user := d.prompts[0].User
	for _, secret := range []string{plantedEmail, "alice", "17850", "85123A", "WHITE METAL"} {
		if strings.Contains(user, secret) {
			t.Fatalf("the prompt holds %q:\n%s", secret, user)
		}
	}
	if !strings.Contains(user, "every product should have a description") || !strings.Contains(user, `"entityKey":["stock_code"]`) {
		t.Fatalf("the prompt misses the goal or schema:\n%s", user)
	}
}

func TestDraftFromGoalRetriesOnceThenFails(t *testing.T) {
	d := &fakeDrafter{replies: []string{"no blocks", reply(catalogFillYAML, validGapsSQL)}}
	if _, err := draftFor(draftReader(), d, DraftRequest{Goal: "fill descriptions"}); err != nil || len(d.prompts) != 2 {
		t.Fatalf("err %v, calls %d", err, len(d.prompts))
	}
	if !strings.Contains(d.prompts[1].User, "could not be used: it did not hold a yaml block and a sql block") {
		t.Fatalf("retry prompt:\n%s", d.prompts[1].User)
	}
	bad := &fakeDrafter{replies: []string{reply("[1, 2]\n", "SELECT 1"), reply("a: [\n", "SELECT 1")}}
	if _, err := draftFor(draftReader(), bad, DraftRequest{Goal: "x"}); !errors.Is(err, ErrDraftFailed) || len(bad.prompts) != 2 {
		t.Fatalf("err %v, calls %d", err, len(bad.prompts))
	}
}

func TestDraftFromGoalReturnsProblems(t *testing.T) {
	tests := []struct {
		name, spec string
		want       []Problem
	}{
		{"unknown key", catalogFillYAML + "owner: me\n", []Problem{{"owner", "is not a known key (line 17, column 1)"}}},
		{"rule", strings.Replace(catalogFillYAML, "holdout: 0.10", "holdout: 0.9", 1), []Problem{{"holdout", "must be between 0.01 and 0.5"}}},
		{"subject", strings.Replace(catalogFillYAML, "subject: stock_code", "subject: sku", 1), []Problem{{"subject", "is not a column of dataset online_retail"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := &fakeDrafter{replies: []string{reply(tt.spec, validGapsSQL)}}
			draft, err := draftFor(draftReader(), d, DraftRequest{Goal: "x"})
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, draft.Problems); diff != "" {
				t.Fatalf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestDraftErrors(t *testing.T) {
	broken := draftReader()
	broken.Sampler = fakeSampler{err: errBoom}
	unconfirmed := DatasetReader{Repo: &fakeRepo{versions: []dataset.Dataset{{}}}}
	tests := []struct {
		name string
		ds   DatasetReader
		d    *fakeDrafter
		want error
	}{
		{"llm down", draftReader(), &fakeDrafter{err: llm.ErrUnavailable}, llm.ErrUnavailable},
		{"sampler down", broken, &fakeDrafter{}, errBoom},
		{"not confirmed", unconfirmed, &fakeDrafter{}, ErrSchemaNotConfirmed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := draftFor(tt.ds, tt.d, DraftRequest{Goal: "x"}); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestBuildDraftPromptLimits(t *testing.T) {
	rows := make([][]string, llm.MaxSampleRows+1)
	if _, err := BuildDraftPrompt(llm.PromptInput{Rows: rows}, dataset.Dataset{}, "x"); !errors.Is(err, llm.ErrTooManyRows) {
		t.Fatalf("err = %v", err)
	}
	wide := llm.PromptInput{Columns: []llm.Column{{Name: strings.Repeat("c", llm.MaxPromptChars)}}}
	if _, err := BuildDraftPrompt(wide, dataset.Dataset{}, "x"); !errors.Is(err, llm.ErrPromptTooLong) {
		t.Fatalf("err = %v", err)
	}
}

func TestExtractBlockAcceptsYml(t *testing.T) {
	if got, ok := extractBlock("```yml\na: 1\n```", "yaml", "yml"); !ok || got != "a: 1\n" {
		t.Fatalf("got %q, ok %v", got, ok)
	}
	if _, ok := extractBlock("```yaml\na: 1\n", "yaml"); ok {
		t.Fatal("an open block was accepted")
	}
}

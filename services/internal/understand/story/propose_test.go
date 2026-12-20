package story

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

var rawValues = []string{"16254", "ZINC LACE BOX", "x.y@example.org"}

type fakeSampler struct {
	sample dataset.Sample
	err    error
	calls  int
}

func (f *fakeSampler) SampleRows(context.Context, dataset.Dataset, int) (dataset.Sample, error) {
	f.calls++
	return f.sample, f.err
}

type fakeLabeler struct {
	labels  llm.SchemaLabels
	err     error
	prompts []llm.Prompt
}

func (f *fakeLabeler) LabelSchema(_ context.Context, p llm.Prompt) (llm.SchemaLabels, error) {
	f.prompts = append(f.prompts, p)
	return f.labels, f.err
}

type versionProfiles map[int][]dataset.ColumnProfile

func (v versionProfiles) ReadProfile(_ context.Context, _ string, version int) ([]dataset.ColumnProfile, error) {
	return v[version], nil
}

func retailSample(rows int) dataset.Sample {
	s := dataset.Sample{Columns: []string{"customer_id", "description", "stock_code", "country", "notes"}}
	for range rows {
		s.Rows = append(s.Rows, []string{"16254.0", "ZINC LACE BOX", "85123A", "France", "x.y@example.org"})
	}
	return s
}

type proposeRig struct {
	repo    *fakeRepo
	sampler *fakeSampler
	labeler *fakeLabeler
	logs    *bytes.Buffer
	deps    ProposeDeps
}

func newProposeRig(rows int) *proposeRig {
	profile := append(retailProfile(), col("notes", "string", 3000, 0, 900))
	r := &proposeRig{
		repo:    &fakeRepo{versions: map[int]dataset.Dataset{2: {ID: "online_retail", Version: 2, Status: dataset.StatusReady, RowCount: 3000}}},
		sampler: &fakeSampler{sample: retailSample(rows)},
		labeler: &fakeLabeler{labels: llm.SchemaLabels{
			EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date", Meanings: map[string]string{"stock_code": "product code"},
		}},
		logs: &bytes.Buffer{},
	}
	r.deps = ProposeDeps{
		Repo: r.repo, Profiles: versionProfiles{1: retailProfile(), 2: profile}, Sampler: r.sampler, Labeler: r.labeler,
		Logger: slog.New(slog.NewJSONHandler(r.logs, nil)),
	}
	return r
}

func (r *proposeRig) assertNoRawValues(t *testing.T) {
	t.Helper()
	stored, err := json.Marshal(r.repo.schemas)
	if err != nil {
		t.Fatal(err)
	}
	var prompts strings.Builder
	for _, p := range r.labeler.prompts {
		prompts.WriteString(p.System + p.User)
	}
	for _, raw := range rawValues {
		for where, text := range map[string]string{"repository": string(stored), "logs": r.logs.String(), "prompt": prompts.String()} {
			if strings.Contains(text, raw) {
				t.Fatalf("%s contains raw value %q: %s", where, raw, text)
			}
		}
	}
}

func TestProposeSchemaAsksTheLLMWithMaskedRows(t *testing.T) {
	rig := newProposeRig(20)
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != dataset.SourceLLM || !got.AcceptedByCEAP() || got.EntityKey[0] != "stock_code" || got.TimeColumn != "invoice_date" {
		t.Fatalf("CEAP accepts a confident reading on its own: %+v", got)
	}
	if !slices.Equal(got.PIIColumns, []string{"customer_id", "notes"}) || len(rig.repo.schemas) != 1 {
		t.Fatalf("PII = %v, stored %d", got.PIIColumns, len(rig.repo.schemas))
	}
	if !strings.Contains(rig.labeler.prompts[0].User, `"France"`) || !strings.Contains(rig.logs.String(), "schema proposed") {
		t.Fatalf("prompt = %s logs = %s", rig.labeler.prompts[0].User, rig.logs)
	}
	rig.assertNoRawValues(t)
}

func TestProposeSchemaFallsBackToRules(t *testing.T) {
	tests := []struct {
		name   string
		rows   int
		err    error
		reason string
	}{
		{"bad output", 5, fmt.Errorf("x: %w", llm.ErrBadOutput), "did not match the tool schema"},
		{"timeout", 5, context.DeadlineExceeded, "timed out"},
		{"service error", 5, errors.New("ValidationException"), "the llm call failed"},
		{"too many rows", 21, nil, "was not sent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rig := newProposeRig(tt.rows)
			rig.labeler.err = tt.err
			got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
			if err != nil {
				t.Fatal(err)
			}
			if got.Source != dataset.SourceRules || !strings.Contains(strings.Join(got.Reasons, ";"), tt.reason) || got.EntityKey[0] != "stock_code" {
				t.Fatalf("schema = %+v", got)
			}
			rig.assertNoRawValues(t)
		})
	}
}

func TestRefreshStoryKeepsTheConfirmedRoles(t *testing.T) {
	rig := newProposeRig(20)
	confirmed := dataset.Schema{Status: dataset.SchemaConfirmed, Source: dataset.SourceUser, EntityKey: []string{"invoice"}, ConfirmedBy: "sub-1"}
	rig.repo.versions[2] = dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusReady, Schema: confirmed}
	rig.labeler.labels.Summary = "Sales lines."
	rig.labeler.labels.Story = llm.Story{About: []string{"Each row is one product line."}, GoodFor: []string{"Filling descriptions"}, RowNoun: "product line"}
	got, err := RefreshStory(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != dataset.SchemaConfirmed || got.EntityKey[0] != "invoice" || got.ConfirmedBy != "sub-1" || got.Summary != "Sales lines." || got.RowNoun != "product line" || got.About[0] != "Each row is one product line." {
		t.Fatalf("schema = %+v", got)
	}
	rig.labeler.err = errors.New("down")
	if _, err := RefreshStory(context.Background(), rig.deps, "online_retail", 2); !errors.Is(err, llm.ErrLabelFailed) {
		t.Fatalf("err = %v", err)
	}
	if _, err := RefreshStory(context.Background(), rig.deps, "missing", 9); err == nil {
		t.Fatal("expected an error for a missing version")
	}
}

func TestRefreshStoryKeepsTheStoredRowNoun(t *testing.T) {
	rig := newProposeRig(20)
	stored := dataset.Schema{Status: dataset.SchemaConfirmed, Source: dataset.SourceUser, EntityKey: []string{"invoice"}, RowNoun: "product line on an invoice"}
	rig.repo.versions[2] = dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusReady, Schema: stored}
	rig.labeler.labels.Story = llm.Story{About: []string{"Each row is one stock item."}, RowNoun: "stock item"}
	got, err := RefreshStory(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.RowNoun != "product line on an invoice" {
		t.Fatalf("row noun = %q", got.RowNoun)
	}
}

func TestRefreshStoryGivesColumnsWithNoMeaningTheProposedOneAndKeepsTheOwners(t *testing.T) {
	rig := newProposeRig(20)
	stored := dataset.Schema{Status: dataset.SchemaConfirmed, Source: dataset.SourceUser, EntityKey: []string{"invoice"}, Meanings: map[string]string{"invoice": "the owner's words"}}
	rig.repo.versions[2] = dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusReady, Schema: stored}
	rig.labeler.labels.Meanings = map[string]string{"invoice": "invoice number", "quantity": "units sold on the line"}
	got, err := RefreshStory(context.Background(), rig.deps, "online_retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Meanings["invoice"] != "the owner's words" || got.Meanings["quantity"] != "units sold on the line" || got.Status != dataset.SchemaConfirmed {
		t.Fatalf("schema = %+v", got)
	}
}

type marks struct{ begun, finished []string }

func (m *marks) Begin(_ context.Context, _ string, _ int, step, trigger string, _ time.Time) error {
	m.begun = append(m.begun, step+":"+trigger)
	return nil
}

func (m *marks) Finish(_ context.Context, _ string, _ int, step, outcome string, _ time.Time) error {
	m.finished = append(m.finished, step+":"+outcome)
	return nil
}

func (m *marks) ReadMarks(context.Context, string, int) ([]timeline.Mark, error) { return nil, nil }

func TestProposeSchemaRecordsTheReadingAndWhoAcceptedIt(t *testing.T) {
	rig := newProposeRig(20)
	m := &marks{}
	rig.deps.Timeline = m
	if _, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(m.begun, []string{"reading:event", "accept:ceap"}) || !slices.Equal(m.finished, []string{"reading:llm", "accept:accepted by CEAP"}) {
		t.Fatalf("marks %+v", m)
	}
	rig, m = newProposeRig(20), &marks{}
	rig.deps.Timeline, rig.labeler.err = m, errors.New("ValidationException")
	got, err := ProposeSchema(context.Background(), rig.deps, "online_retail", 2)
	if err != nil || got.Status != dataset.SchemaProposed || len(m.begun) != 1 {
		t.Fatalf("a rules-only reading waits for a person: %+v %+v %v", got, m, err)
	}
}

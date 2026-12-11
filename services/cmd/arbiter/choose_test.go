package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/app"
	"github.com/quannh0308/ceap/services/internal/chooser"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

const runID = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"

type recordingDynamo struct {
	program, run map[string]types.AttributeValue
	puts         []*dynamodb.PutItemInput
	updates      []*dynamodb.UpdateItemInput
}

func (f *recordingDynamo) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.program}, nil
}

func (f *recordingDynamo) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return &dynamodb.QueryOutput{Items: []map[string]types.AttributeValue{f.run}}, nil
}

func (f *recordingDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.puts = append(f.puts, in)
	return &dynamodb.PutItemOutput{}, nil
}

func (f *recordingDynamo) TransactWriteItems(context.Context, *dynamodb.TransactWriteItemsInput, ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error) {
	return &dynamodb.TransactWriteItemsOutput{}, nil
}

func (f *recordingDynamo) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	f.updates = append(f.updates, in)
	return &dynamodb.UpdateItemOutput{}, nil
}

type fakeGaps struct {
	counts   chooser.Counts
	eligible []chooser.Gap
	failAt   int
	calls    int
}

func (f *fakeGaps) step() error {
	f.calls++
	if f.calls == f.failAt {
		return chooser.ErrQueryFailed
	}
	return nil
}

func (f *fakeGaps) ReadCounts(context.Context, chooser.RunRef) (chooser.Counts, int64, error) {
	return f.counts, 1 << 20, f.step()
}

func (f *fakeGaps) ReadEligibleGaps(context.Context, chooser.RunRef) ([]chooser.Gap, int64, error) {
	return f.eligible, 2 << 20, f.step()
}

func (f *fakeGaps) ReadSample(context.Context, chooser.RunRef) ([]chooser.Gap, int64, error) {
	return f.eligible[:min(2, len(f.eligible))], 1 << 20, f.step()
}

type fakeWriter struct {
	props []chooser.Proposal
	err   error
}

func (f *fakeWriter) WriteProposals(_ context.Context, _ chooser.RunRef, props []chooser.Proposal, _ time.Time) error {
	f.props = props
	return f.err
}

type fakePublisher struct {
	sent []any
	err  error
}

func (f *fakePublisher) Publish(_ context.Context, detailType string, detail any) error {
	f.sent = append(f.sent, detailType, detail)
	return f.err
}

func buildDeps(t *testing.T, n int) (chooseDeps, *recordingDynamo, *fakeWriter, *fakePublisher) {
	t.Helper()
	db := &recordingDynamo{}
	spec, _ := fs.ReadFile(app.OpenTemplates(apps.Catalog), "catalog-fill/program.yaml")
	v := program.Version{ID: "catalog-fill", Version: 3, SpecYAML: string(spec), GapsSQL: "SELECT 1", CreatedAt: time.Unix(0, 0)}
	run := store.Run{RunID: runID, ProgramID: "catalog-fill", Mode: "dry_run", Status: "running", RunDay: "2026-12-09", ProgramVersion: 3, DatasetRows: 4000}
	if err := store.NewPrograms(db, "t").PutProgramVersion(context.Background(), v); err != nil {
		t.Fatal(err)
	}
	if err := store.NewRuns(db, "t").PutRun(context.Background(), run); err != nil {
		t.Fatal(err)
	}
	db.program, db.run, db.puts = db.puts[0].Item, db.puts[1].Item, nil
	gaps := &fakeGaps{counts: chooser.Counts{Gaps: n + 11, Subjects: n + 11, NotEligible: map[string]int{"exclude:discontinued": 11}}}
	for i := range n {
		gaps.eligible = append(gaps.eligible, chooser.Gap{GapID: fmt.Sprintf("g%03d", i), Subject: fmt.Sprint(i), Field: "description", Eligible: true})
	}
	writer, events := &fakeWriter{}, &fakePublisher{}
	deps := chooseDeps{
		runs: store.NewRuns(db, "t"), programs: store.NewPrograms(db, "t"), gaps: gaps, writer: writer, events: events,
		files: &fakeFiles{}, newAutofill: newFakeAutofill(nil), now: func() time.Time { return time.Unix(0, 0) },
		executors: func(context.Context, string) (chooser.ExecutorSet, error) {
			return chooser.Connected{AskChannels: map[string]bool{"webhook": true}}, nil
		},
	}
	return deps, db, writer, events
}

func TestChooseProposesStoresThePreviewAndWritesNoActionItem(t *testing.T) {
	deps, db, writer, events := buildDeps(t, 50)
	in := chooseInput{RunID: runID, Mode: "dry_run", Glue: glueStats{ExecutionTime: 120, Workers: 2}}
	out, err := newHandler(deps, arbitrateDeps{})(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"auto_fill": 0, "ask": 50, "none": 0}
	if diff := cmp.Diff(chooseOutput{RunID: runID, Mode: "dry_run", Proposed: want}, out); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
	if len(writer.props) != 50 || writer.props[0].Choice == nil {
		t.Fatalf("proposals %d", len(writer.props))
	}
	if len(db.puts) != 0 || len(db.updates) != 1 {
		t.Fatalf("puts %d, updates %d", len(db.puts), len(db.updates))
	}
	key := db.updates[0].Key["sk"].(*types.AttributeValueMemberS).Value
	if !strings.HasPrefix(key, "RUN#") || !strings.Contains(*db.updates[0].UpdateExpression, "preview") {
		t.Fatalf("update %s: %s", key, *db.updates[0].UpdateExpression)
	}
	found := events.sent[1].(gapsFound)
	if events.sent[0] != "GapsFound" || found.Gaps != 61 || found.NotEligible["exclude:discontinued"] != 11 {
		t.Fatalf("event %v", events.sent)
	}
	detail := events.sent[3].(actionsChosen)
	if events.sent[2] != "ActionsChosen" || detail.ProgramID != "catalog-fill" || detail.Proposed["ask"] != 50 {
		t.Fatalf("event %v", events.sent)
	}
}

func TestChooseFailures(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*chooseDeps, *chooseInput)
		want  error
		n     int
		match string
	}{
		{"unknown mode", func(_ *chooseDeps, in *chooseInput) { in.Mode = "replay" }, nil, 1, "not supported"},
		{"counts fail", func(d *chooseDeps, _ *chooseInput) { d.gaps.(*fakeGaps).failAt = 1 }, chooser.ErrQueryFailed, 1, ""},
		{"eligible fail", func(d *chooseDeps, _ *chooseInput) { d.gaps.(*fakeGaps).failAt = 2 }, chooser.ErrQueryFailed, 1, ""},
		{"sample fails", func(d *chooseDeps, _ *chooseInput) { d.gaps.(*fakeGaps).failAt = 3 }, chooser.ErrQueryFailed, 1, ""},
		{"too many gaps", func(*chooseDeps, *chooseInput) {}, chooser.ErrTooManyGaps, chooser.MaxEligibleGaps + 1, "too_many_gaps"},
		{"write fails", func(d *chooseDeps, _ *chooseInput) { d.writer.(*fakeWriter).err = chooser.ErrWriteFailed }, chooser.ErrWriteFailed, 1, "write_failed"},
		{"event fails", func(d *chooseDeps, _ *chooseInput) { d.events.(*fakePublisher).err = errors.New("boom") }, nil, 1, "boom"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			deps, _, _, _ := buildDeps(t, tc.n)
			in := chooseInput{RunID: runID, Mode: "dry_run"}
			tc.edit(&deps, &in)
			_, err := chooseActions(context.Background(), deps, in)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || !strings.Contains(err.Error(), tc.match) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestChooseFailsOnABrokenProgram(t *testing.T) {
	deps, db, _, _ := buildDeps(t, 1)
	db.program["specYaml"] = &types.AttributeValueMemberS{Value: "program: [x"}
	if _, err := chooseActions(context.Background(), deps, chooseInput{RunID: runID, Mode: "dry_run"}); !errors.Is(err, program.ErrInvalidProgram) {
		t.Fatalf("err = %v", err)
	}
}

func TestCountDPUSeconds(t *testing.T) {
	if got := countDPUSeconds(glueStats{ExecutionTime: 120, Workers: 2}); got != 240 {
		t.Fatalf("got %v", got)
	}
	if got := countDPUSeconds(glueStats{ExecutionTime: 120, Workers: 2, DPUSeconds: 90}); got != 90 {
		t.Fatalf("got %v", got)
	}
}

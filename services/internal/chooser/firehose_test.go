package chooser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/firehose/types"
	"github.com/google/go-cmp/cmp"
)

type fakeFirehose struct {
	batches  [][]types.Record
	failures []int
	err      error
}

func (f *fakeFirehose) PutRecordBatch(_ context.Context, in *firehose.PutRecordBatchInput, _ ...func(*firehose.Options)) (*firehose.PutRecordBatchOutput, error) {
	f.batches = append(f.batches, in.Records)
	if f.err != nil {
		return nil, f.err
	}
	out := &firehose.PutRecordBatchOutput{FailedPutCount: aws.Int32(0)}
	failing := 0
	if len(f.failures) > 0 {
		failing, f.failures = f.failures[0], f.failures[1:]
	}
	for i := range in.Records {
		entry := types.PutRecordBatchResponseEntry{RecordId: aws.String(fmt.Sprint(i))}
		if i < failing {
			entry.ErrorCode = aws.String("ServiceUnavailableException")
		}
		out.RequestResponses = append(out.RequestResponses, entry)
	}
	out.FailedPutCount = aws.Int32(int32(failing))
	return out, nil
}

var chosenAt = time.Date(2026, 12, 9, 10, 3, 12, 0, time.UTC)

func manyProposals(n int) []Proposal {
	props := make([]Proposal, n)
	for i := range props {
		props[i] = Proposal{GapID: fmt.Sprintf("g%04d", i), Subject: "s", Kind: "auto_fill", Note: NoteNoExecutor}
	}
	return props
}

func TestWriteProposalsSendsBatchesOf500(t *testing.T) {
	fake := &fakeFirehose{}
	if err := NewProposalWriter(fake, "ceap-dev-actions", noSleep).WriteProposals(context.Background(), testRun, manyProposals(1201), chosenAt); err != nil {
		t.Fatal(err)
	}
	sizes := []int{}
	for _, b := range fake.batches {
		sizes = append(sizes, len(b))
	}
	if diff := cmp.Diff([]int{500, 500, 201}, sizes); diff != "" {
		t.Fatalf("batches (-want +got):\n%s", diff)
	}
	var got map[string]any
	if err := json.Unmarshal(fake.batches[0][0].Data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"run_id": testRun.RunID, "program": "catalog-fill", "gap_id": "g0000", "subject": "s", "kind": "auto_fill",
		"note": "executor_missing", "status": "proposed", "action_id": nil, "confidence": nil, "dry_run": true,
		"chosen_at": "2026-12-09T10:03:12.000Z", "executed_at": nil, "p_success": nil, "cost": nil, "ev": nil, "person_key": nil, "arm": nil,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("record (-want +got):\n%s", diff)
	}
}

func TestWriteProposalsRetriesOnlyTheFailedRecords(t *testing.T) {
	fake := &fakeFirehose{failures: []int{3, 1}}
	if err := NewProposalWriter(fake, "s", noSleep).WriteProposals(context.Background(), testRun, manyProposals(10), chosenAt); err != nil {
		t.Fatal(err)
	}
	if len(fake.batches) != 3 || len(fake.batches[1]) != 3 || len(fake.batches[2]) != 1 {
		t.Fatalf("batches %d", len(fake.batches))
	}
}

func TestWriteProposalsFailsAfterThreeRetries(t *testing.T) {
	cases := []struct {
		name string
		fake *fakeFirehose
	}{
		{"records keep failing", &fakeFirehose{failures: []int{1, 1, 1, 1}}},
		{"the call keeps failing", &fakeFirehose{err: errors.New("boom")}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := NewProposalWriter(tc.fake, "s", noSleep).WriteProposals(context.Background(), testRun, manyProposals(2), chosenAt)
			if !errors.Is(err, ErrWriteFailed) || len(tc.fake.batches) != 1+FirehoseRetries {
				t.Fatalf("err %v after %d calls", err, len(tc.fake.batches))
			}
		})
	}
	stop := func(context.Context, time.Duration) error { return context.Canceled }
	err := NewProposalWriter(&fakeFirehose{failures: []int{1}}, "s", stop).WriteProposals(context.Background(), testRun, manyProposals(1), chosenAt)
	if !errors.Is(err, ErrWriteFailed) || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled: %v", err)
	}
}

func TestWriteProposalsKeepsTheConfidence(t *testing.T) {
	fake := &fakeFirehose{}
	props := []Proposal{{GapID: "g", Subject: "s", Kind: "ask", Confidence: confidence(0.75)}}
	if err := NewProposalWriter(fake, "s", noSleep).WriteProposals(context.Background(), testRun, props, chosenAt); err != nil {
		t.Fatal(err)
	}
	var got ActionRecord
	if err := json.Unmarshal(fake.batches[0][0].Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Confidence == nil || *got.Confidence != 0.75 || got.Note != nil {
		t.Fatalf("record %+v", got)
	}
	if err := NewProposalWriter(fake, "s", noSleep).WriteProposals(context.Background(), testRun, nil, chosenAt); err != nil || len(fake.batches) != 1 {
		t.Fatalf("empty write: %v, %d batches", err, len(fake.batches))
	}
}

func TestWriteProposalsOfALiveRunMarksThemSkipped(t *testing.T) {
	fake := &fakeFirehose{}
	live := testRun
	live.Mode = ModeLive
	if err := NewProposalWriter(fake, "s", noSleep).WriteProposals(context.Background(), live, manyProposals(1), chosenAt); err != nil {
		t.Fatal(err)
	}
	var got ActionRecord
	if err := json.Unmarshal(fake.batches[0][0].Data, &got); err != nil {
		t.Fatal(err)
	}
	if got.DryRun || got.Status != StatusSkipped {
		t.Fatalf("record %+v", got)
	}
}

func TestSendRecordsRejectsARecordItCannotEncode(t *testing.T) {
	err := NewProposalWriter(&fakeFirehose{}, "s", noSleep).SendRecords(context.Background(), []any{make(chan int)})
	if err == nil {
		t.Fatal("a channel cannot be encoded")
	}
	if got := FormatTimestamp(chosenAt); got != chosenAt.UTC().Format("2006-01-02T15:04:05.000Z") {
		t.Fatalf("timestamp %s", got)
	}
}

func TestBuildActionRecordCarriesTheChosenValue(t *testing.T) {
	p := Proposal{GapID: "g1", Kind: "ask", Choice: &Choice{Index: 0, Chosen: Option{Kind: "ask", PSuccess: 0.2, Cost: 0.1, EV: 0.1}}}
	rec := BuildActionRecord(testRun, p, time.Unix(0, 0))
	if rec.PSuccess == nil || *rec.PSuccess != 0.2 || *rec.Cost != 0.1 || *rec.EV != 0.1 || rec.PersonKey != nil {
		t.Fatalf("record %+v", rec)
	}
	p.Choice.Index = -1
	if rec := BuildActionRecord(testRun, p, time.Unix(0, 0)); rec.EV != nil {
		t.Fatalf("a gap with kind none has no value: %+v", rec)
	}
}

func TestBuildActionRecordWritesTheArmOfLiveRuns(t *testing.T) {
	live := testRun
	live.Mode = ModeLive
	cases := []struct {
		name       string
		arm        Arm
		wantStatus string
		wantArm    string
	}{
		{"treated", "", StatusSkipped, "treated"},
		{"holdout", ArmHoldout, StatusHeldOut, "holdout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := BuildActionRecord(live, Proposal{GapID: "g", Kind: KindNone, Arm: tc.arm}, time.Unix(0, 0))
			if rec.Status != tc.wantStatus || rec.Arm == nil || *rec.Arm != tc.wantArm {
				t.Fatalf("record %+v", rec)
			}
		})
	}
}

func TestBuildActionRecordCarriesTheHoldScore(t *testing.T) {
	p := Proposal{GapID: "g1", Kind: "hold", Choice: &Choice{Index: 0, Chosen: Option{Kind: "hold", PSuccess: 0.93}}}
	if rec := BuildActionRecord(testRun, p, time.Unix(0, 0)); rec.Score == nil || *rec.Score != 0.93 {
		t.Fatalf("record %+v", rec)
	}
	p.Kind = "ask"
	if rec := BuildActionRecord(testRun, p, time.Unix(0, 0)); rec.Score != nil {
		t.Fatalf("an ask has no score: %+v", rec)
	}
}

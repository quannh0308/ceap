package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/agent"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type runReader struct {
	gen.StrictServerInterface
	err error
}

func (r runReader) GetRun(_ context.Context, req gen.GetRunRequestObject) (gen.GetRunResponseObject, error) {
	return gen.GetRun200JSONResponse{RunId: req.Id, Status: "failed"}, r.err
}

func (r runReader) ListProgramRuns(_ context.Context, _ gen.ListProgramRunsRequestObject) (gen.ListProgramRunsResponseObject, error) {
	return gen.ListProgramRuns200JSONResponse{}, r.err
}

func TestAgentToolsAreReadOnly(t *testing.T) {
	var names []string
	for _, tool := range buildAgentTools(access.Wrap(runReader{}, access.Config{})) {
		names = append(names, tool.Name)
	}
	for _, write := range []string{api.ToolStartRun, api.ToolApproveRun, "draft_program", "preview_actions"} {
		if slices.Contains(names, write) {
			t.Fatalf("agent holds %s", write)
		}
	}
	if len(names) != 2+len(agentReadTools) || names[0] != "get_run" {
		t.Fatalf("got %v", names)
	}
}

func TestGetRunToolReadsTheRun(t *testing.T) {
	tools := buildAgentTools(access.Wrap(runReader{}, access.Config{}))
	out, err := tools[0].Call(context.Background(), json.RawMessage(`{"id":"R1"}`))
	if err != nil || !strings.Contains(out, `"runId":"R1"`) {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := tools[1].Call(context.Background(), json.RawMessage(`{"id":"p"}`)); err != nil {
		t.Fatal(err)
	}
	failing := buildAgentTools(access.Wrap(runReader{err: errors.New("boom")}, access.Config{}))
	if out, _ := failing[0].Call(context.Background(), json.RawMessage(`{"id":"R1"}`)); !strings.Contains(out, "message") {
		t.Fatalf("got %s", out)
	}
	if _, err := tools[0].Call(context.Background(), json.RawMessage(`nope`)); err == nil {
		t.Fatal("want error")
	}
	if _, err := tools[1].Call(context.Background(), json.RawMessage(`nope`)); err == nil {
		t.Fatal("want error")
	}
}

type itemRecorder struct {
	items []agent.Item
	err   error
}

func (r *itemRecorder) HandleItem(_ context.Context, item agent.Item) (agent.Outcome, error) {
	r.items = append(r.items, item)
	return agent.OutcomeFiled, r.err
}

func TestHandleAttentionSkipsOtherEventsAndReportsFailures(t *testing.T) {
	rec := &itemRecorder{}
	h := handleAttention(rec, slog.New(slog.DiscardHandler))
	ev := events.SQSEvent{Records: []events.SQSMessage{
		{MessageId: "m1", Body: `{"source":"ceap","detail-type":"RunStarted","detail":{}}`},
		{MessageId: "m2", Body: `{"source":"ceap","detail-type":"ConnectionDisabled","detail":{"itemId":"conn-p","subject":"p"}}`},
	}}
	resp, _ := h(context.Background(), ev)
	if len(rec.items) != 1 || len(resp.BatchItemFailures) != 0 {
		t.Fatalf("%v %v", rec.items, resp)
	}
	rec.err = errors.New("boom")
	resp, _ = h(context.Background(), ev)
	if len(resp.BatchItemFailures) != 1 || resp.BatchItemFailures[0].ItemIdentifier != "m2" {
		t.Fatalf("%v", resp)
	}
}

func TestReadFloatFallsBack(t *testing.T) {
	if readFloat("", 0.25) != 0.25 || readFloat("-1", 0.25) != 0.25 || readFloat("0.5", 0.25) != 0.5 {
		t.Fatal("wrong")
	}
}

func TestReadOnlyDepsDropWriters(t *testing.T) {
	d := readOnlyDeps(api.Deps{Tokens: &api.DynamoTokens{}})
	if d.Tokens != nil || d.Starter != nil || d.Events != nil {
		t.Fatal("writer kept")
	}
	_ = proposalAudit{log: store.NewAudit(nil, "t", "dev")}
}

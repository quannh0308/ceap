package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

var workNow = time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)

type fakeRuns struct {
	ended    []app.ConnectorRun
	claimErr error
}

func (f *fakeRuns) PutQueuedRun(context.Context, app.ConnectorRun) error { return nil }
func (f *fakeRuns) ClaimRun(context.Context, app.ConnectorRun, int, time.Time) error {
	return f.claimErr
}
func (f *fakeRuns) FinishRun(_ context.Context, run app.ConnectorRun, _ time.Time) error {
	f.ended = append(f.ended, run)
	return nil
}
func (f *fakeRuns) FailRun(_ context.Context, run app.ConnectorRun, _ time.Time) error {
	f.ended = append(f.ended, run)
	return nil
}
func (f *fakeRuns) GetRun(context.Context, string) (app.RunRecord, error) {
	return app.RunRecord{}, app.ErrRunNotFound
}

type missingConnectors struct{}

func (missingConnectors) GetConnector(context.Context, string, string) (app.ConnectorLink, error) {
	return app.ConnectorLink{}, app.ErrConnectorNotEnabled
}
func (missingConnectors) TakeConnectorLock(context.Context, string, string, time.Time) error {
	return nil
}
func (missingConnectors) ReleaseConnectorLock(context.Context, string, string) error { return nil }
func (missingConnectors) RecordConnectorRun(context.Context, app.ConnectorRun) error { return nil }

func buildEvent(bodies ...string) events.SQSEvent {
	ev := events.SQSEvent{}
	for i, b := range bodies {
		ev.Records = append(ev.Records, events.SQSMessage{MessageId: string(rune('a' + i)), Body: b, Attributes: map[string]string{"ApproximateReceiveCount": "2"}})
	}
	return ev
}

func TestHandleRecords(t *testing.T) {
	item := `{"kind":"connector_run","runId":"r1","appId":"csv-url-connector","datasetId":"online_retail"}`
	tests := []struct {
		name       string
		deadLetter bool
		claimErr   error
		wantStatus string
		wantFails  int
	}{
		{"worker ends a run with no connector failed", false, nil, app.RunFailed, 1},
		{"duplicate delivery is acknowledged", false, app.ErrRunClaimed, "", 0},
		{"claim error retries", false, errors.New("boom"), "", 1},
		{"dead letter gives up", true, nil, app.RunFailed, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			runs := &fakeRuns{claimErr: tc.claimErr}
			deps := app.WorkDeps{Connector: app.ConnectorDeps{Connectors: missingConnectors{}}, Runs: runs}
			out, err := handleRecords(deps, tc.deadLetter, func() time.Time { return workNow })(context.Background(), buildEvent(item, `{`))
			if err != nil || len(out.BatchItemFailures) != tc.wantFails {
				t.Fatalf("out %+v err %v", out, err)
			}
			checkEnded(t, runs.ended, tc.wantStatus, tc.deadLetter)
		})
	}
	if nowUTC().Location() != time.UTC {
		t.Fatal("now must be UTC")
	}
}

func checkEnded(t *testing.T, ended []app.ConnectorRun, status string, deadLetter bool) {
	t.Helper()
	if status == "" {
		return
	}
	if len(ended) != 1 || ended[0].Status != status {
		t.Fatalf("ended %+v", ended)
	}
	if deadLetter && ended[0].Reason != app.ReasonGaveUp {
		t.Fatalf("reason %s", ended[0].Reason)
	}
}

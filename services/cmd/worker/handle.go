package main

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const modeDeadLetter = "dead_letter"

func nowUTC() time.Time { return time.Now().UTC() }

func handleRecords(deps app.WorkDeps, deadLetter bool, now func() time.Time) func(context.Context, events.SQSEvent) (events.SQSEventResponse, error) {
	return func(ctx context.Context, ev events.SQSEvent) (events.SQSEventResponse, error) {
		var out events.SQSEventResponse
		for i := range ev.Records {
			if err := handleRecord(ctx, deps, &ev.Records[i], deadLetter, now()); err != nil {
				out.BatchItemFailures = append(out.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: ev.Records[i].MessageId})
			}
		}
		return out, nil
	}
}

func handleRecord(ctx context.Context, deps app.WorkDeps, rec *events.SQSMessage, deadLetter bool, now time.Time) error {
	item, err := app.ParseWorkItem(rec.Body, rec.MessageId)
	if errors.Is(err, app.ErrBadWorkItem) || errors.Is(err, app.ErrUnknownWorkKey) {
		slog.ErrorContext(ctx, "dropped work item", "message", rec.MessageId, "error", err)
		return nil
	}
	if deadLetter {
		run, err := app.GiveUpWork(ctx, deps, item, now)
		slog.ErrorContext(ctx, "work item gave up", "runId", run.RunID, "dataset", run.DatasetID, "error", err)
		return err
	}
	receives, _ := strconv.Atoi(rec.Attributes["ApproximateReceiveCount"])
	run, err := app.DoWork(ctx, deps, item, receives, now)
	slog.InfoContext(ctx, "work item done", "runId", item.RunID, "dataset", item.DatasetID, "status", run.Status,
		"version", run.Version, "reason", run.Reason, "attempt", receives, "error", err)
	return err
}

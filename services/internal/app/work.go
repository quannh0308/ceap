package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

const (
	WorkConnectorRun  = "connector_run"
	RunQueued         = "queued"
	RunRunning        = "running"
	WorkerCallTimeout = 10 * time.Minute
	ReasonGaveUp      = "gave_up_after_retries"
	ReasonBusy        = "another run for this dataset was in progress"
)

var (
	ErrRunClaimed     = errors.New("the connector run was already claimed by another delivery")
	ErrBadWorkItem    = errors.New("the work item is not valid")
	ErrRunNotFound    = errors.New("the connector run does not exist")
	ErrNoQueue        = errors.New("the stage has no work queue")
	ErrUnknownWorkKey = errors.New("the work item kind is not known")
)

type WorkItem struct {
	Kind           string `json:"kind"`
	RunID          string `json:"runId,omitempty"`
	AppID          string `json:"appId"`
	DatasetID      string `json:"datasetId"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Attempt        int    `json:"attempt,omitempty"`
}

type RunRecord struct {
	ConnectorRun
	StartedAt *time.Time
	EndedAt   *time.Time
}

type WorkQueue interface {
	SendWork(ctx context.Context, item WorkItem) error
}

type RunStore interface {
	PutQueuedRun(ctx context.Context, run ConnectorRun) error
	ClaimRun(ctx context.Context, run ConnectorRun, attempt int, now time.Time) error
	FinishRun(ctx context.Context, run ConnectorRun, now time.Time) error
	FailRun(ctx context.Context, run ConnectorRun, now time.Time) error
	GetRun(ctx context.Context, runID string) (RunRecord, error)
}

type WorkDeps struct {
	Connector ConnectorDeps
	Runs      RunStore
	Queue     WorkQueue
}

func ParseWorkItem(body, messageID string) (WorkItem, error) {
	var item WorkItem
	if err := json.Unmarshal([]byte(body), &item); err != nil {
		return WorkItem{}, fmt.Errorf("decode work item: %w", ErrBadWorkItem)
	}
	if item.Kind == "" && item.AppID != "" {
		item.Kind = WorkConnectorRun
	}
	if item.Kind != WorkConnectorRun {
		return WorkItem{}, fmt.Errorf("work item kind %q: %w", item.Kind, ErrUnknownWorkKey)
	}
	if item.AppID == "" || item.DatasetID == "" {
		return WorkItem{}, fmt.Errorf("work item needs appId and datasetId: %w", ErrBadWorkItem)
	}
	if item.RunID == "" {
		item.RunID = messageID
	}
	if item.IdempotencyKey == "" {
		item.IdempotencyKey = IdempotencyKey(item.RunID, 1)
	}
	return item, nil
}

func QueueConnectorRun(ctx context.Context, deps WorkDeps, appID, datasetID string, now time.Time) (ConnectorRun, error) {
	if deps.Queue == nil {
		return ConnectorRun{}, ErrNoQueue
	}
	if _, err := deps.Connector.Connectors.GetConnector(ctx, datasetID, appID); err != nil {
		return ConnectorRun{}, fmt.Errorf("queue connector %s for %s: %w", appID, datasetID, err)
	}
	run := ConnectorRun{RunID: deps.Connector.NewRunID(), AppID: appID, DatasetID: datasetID, Status: RunQueued, At: now.UTC()}
	if err := deps.Runs.PutQueuedRun(ctx, run); err != nil {
		return ConnectorRun{}, err
	}
	item := WorkItem{Kind: WorkConnectorRun, RunID: run.RunID, AppID: appID, DatasetID: datasetID, IdempotencyKey: IdempotencyKey(run.RunID, 1), Attempt: 1}
	if err := deps.Queue.SendWork(ctx, item); err != nil {
		return ConnectorRun{}, fmt.Errorf("queue connector run %s: %w", run.RunID, err)
	}
	_ = deps.Connector.Connectors.RecordConnectorRun(ctx, run)
	return run, nil
}

func DoWork(ctx context.Context, deps WorkDeps, item WorkItem, receiveCount int, now time.Time) (ConnectorRun, error) {
	run := ConnectorRun{RunID: item.RunID, AppID: item.AppID, DatasetID: item.DatasetID, Status: RunRunning, At: now.UTC()}
	err := deps.Runs.ClaimRun(ctx, run, max(receiveCount, 1), now)
	if errors.Is(err, ErrRunClaimed) {
		return ConnectorRun{}, nil
	}
	if err != nil {
		return ConnectorRun{}, err
	}
	_ = deps.Connector.Connectors.RecordConnectorRun(ctx, run)
	cdeps := deps.Connector
	cdeps.NewRunID = func() string { return item.RunID }
	cdeps.Timeout = WorkerCallTimeout
	done, err := TriggerConnector(ctx, cdeps, item.AppID, item.DatasetID, now)
	if errors.Is(err, ErrConnectorBusy) {
		done, err = ConnectorRun{RunID: item.RunID, AppID: item.AppID, DatasetID: item.DatasetID, Status: RunFailed, Reason: ReasonBusy, At: now.UTC()}, nil
	}
	if err != nil && done.Status == "" {
		done = ConnectorRun{RunID: item.RunID, AppID: item.AppID, DatasetID: item.DatasetID, Status: RunFailed, Reason: err.Error(), At: now.UTC()}
	}
	if finishErr := deps.Runs.FinishRun(ctx, done, now); finishErr != nil {
		return done, errors.Join(err, finishErr)
	}
	return done, err
}

func GiveUpWork(ctx context.Context, deps WorkDeps, item WorkItem, now time.Time) (ConnectorRun, error) {
	run := ConnectorRun{RunID: item.RunID, AppID: item.AppID, DatasetID: item.DatasetID, Status: RunFailed, Reason: ReasonGaveUp, At: now.UTC()}
	if err := deps.Runs.FailRun(ctx, run, now); err != nil {
		return run, err
	}
	_ = deps.Connector.Connectors.RecordConnectorRun(ctx, run)
	return run, nil
}

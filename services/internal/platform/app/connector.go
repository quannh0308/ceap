package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	ConnectorLockTTL  = time.Hour
	ConnectorTimeout  = 27 * time.Second
	ConnectorFileName = "connector.csv"
	RunUploaded       = "uploaded"
	RunFailed         = "failed"
	RunHandoff        = "handoff"
)

var (
	ErrConnectorBusy       = errors.New("a connector run for this dataset is already in progress")
	ErrConnectorNotEnabled = errors.New("the connector is not enabled for this dataset")
)

type UploadTarget struct {
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

type ConnectorRequest struct {
	Contract  int               `json:"contract"`
	RunID     string            `json:"runId"`
	DatasetID string            `json:"datasetId"`
	Version   int               `json:"version"`
	Upload    UploadTarget      `json:"upload"`
	MaxBytes  int64             `json:"maxBytes"`
	Config    map[string]string `json:"config"`
}

type ConnectorLink struct {
	DatasetID    string
	AppID        string
	Name         string
	Schedule     string
	ScheduleName string
	Target       Target
	Config       map[string]string
	EnabledBy    string
	EnabledAt    time.Time
	Last         *ConnectorRun
}

type ConnectorRun struct {
	RunID     string
	DatasetID string
	AppID     string
	Version   int
	Status    string
	Reason    string
	At        time.Time
}

type ConnectorStore interface {
	GetConnector(ctx context.Context, datasetID, appID string) (ConnectorLink, error)
	TakeConnectorLock(ctx context.Context, datasetID, runID string, now time.Time) error
	ReleaseConnectorLock(ctx context.Context, datasetID, runID string) error
	RecordConnectorRun(ctx context.Context, run ConnectorRun) error
}

type VersionFailer interface {
	FailPendingVersion(ctx context.Context, id string, version int, reason string, now time.Time) error
}

type KeyReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

// Indexer runs connectors that build an app's index from a dataset instead of bringing a new version.
type Indexer interface {
	Handles(appID, name string) bool
	IndexSource(ctx context.Context, link *ConnectorLink, run ConnectorRun) ConnectorRun
}

// LogStarter starts the platform log run for a logs connector's handoff; the app itself reads no file.
type LogStarter interface {
	Handles(appID, name string) bool
	Start(ctx context.Context, datasetID, sourceID, timeField string, now time.Time) (int, error)
}

type ConnectorDeps struct {
	Logs       LogStarter
	Indexer    Indexer
	Connectors ConnectorStore
	Datasets   dataset.Repository
	Versions   VersionFailer
	Presigner  dataset.Presigner
	Invoker    Invoker
	Keys       KeyReader
	Stage      string
	NewRunID   func() string
	Timeout    time.Duration
}

func TriggerConnector(ctx context.Context, deps ConnectorDeps, appID, datasetID string, now time.Time) (ConnectorRun, error) {
	link, err := deps.Connectors.GetConnector(ctx, datasetID, appID)
	if err != nil {
		return ConnectorRun{}, fmt.Errorf("trigger connector %s for %s: %w", appID, datasetID, err)
	}
	run := ConnectorRun{RunID: deps.NewRunID(), DatasetID: datasetID, AppID: appID, At: now.UTC()}
	if err := deps.Connectors.TakeConnectorLock(ctx, datasetID, run.RunID, now); err != nil {
		return ConnectorRun{}, fmt.Errorf("trigger connector %s for %s: %w", appID, datasetID, err)
	}
	switch {
	case deps.Logs != nil && deps.Logs.Handles(link.AppID, link.Name):
		run = handOff(ctx, deps, &link, run, now)
	case deps.Indexer != nil && deps.Indexer.Handles(link.AppID, link.Name):
		run = deps.Indexer.IndexSource(ctx, &link, run)
	default:
		run = fetchVersion(ctx, deps, &link, run, now)
	}
	err = deps.Connectors.RecordConnectorRun(ctx, run)
	if releaseErr := deps.Connectors.ReleaseConnectorLock(ctx, datasetID, run.RunID); releaseErr != nil {
		err = errors.Join(err, releaseErr)
	}
	if err != nil {
		return run, fmt.Errorf("finish connector run %s: %w", run.RunID, err)
	}
	return run, nil
}

func fetchVersion(ctx context.Context, deps ConnectorDeps, link *ConnectorLink, run ConnectorRun, now time.Time) ConnectorRun {
	reg := dataset.Registration{ID: link.DatasetID, Format: dataset.FormatCSV, FileName: ConnectorFileName}
	d, upload, err := dataset.RegisterDataset(ctx, deps.Datasets, deps.Presigner, reg, now)
	if err != nil {
		run.Status, run.Reason = RunFailed, err.Error()
		return run
	}
	run.Version = d.Version
	reason := callConnector(ctx, deps, link, &run, upload)
	if reason == "" {
		run.Status = RunUploaded
		return run
	}
	run.Status, run.Reason = RunFailed, reason
	if err := deps.Versions.FailPendingVersion(ctx, link.DatasetID, d.Version, reason, now); err != nil {
		run.Reason += "; " + err.Error()
	}
	return run
}

func callConnector(ctx context.Context, deps ConnectorDeps, link *ConnectorLink, run *ConnectorRun, upload dataset.Upload) string {
	reply, reason := callApp(ctx, deps, link, ConnectorRequest{
		Contract: Contract, RunID: run.RunID, DatasetID: link.DatasetID, Version: run.Version,
		Upload: UploadTarget{URL: upload.URL, Fields: upload.Fields}, MaxBytes: dataset.MaxUploadBytes, Config: link.Config,
	})
	if reason != "" {
		return reason
	}
	if reply.Status != StatusSent {
		return readReplyReason(reply)
	}
	return ""
}

func readReplyReason(reply ChannelReply) string {
	var body struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(reply.Result, &body) == nil && body.Error != "" {
		return body.Error
	}
	return "the connector replied " + reply.Status
}

// handOff asks a logs connector for its source and starts the platform log run on it; the reply names the source
// only, and it must be the one chosen at install.
func handOff(ctx context.Context, deps ConnectorDeps, link *ConnectorLink, run ConnectorRun, now time.Time) ConnectorRun {
	run.Status = RunFailed
	reply, reason := callApp(ctx, deps, link, ConnectorRequest{Contract: Contract, RunID: run.RunID, DatasetID: link.DatasetID, Config: link.Config})
	if reason != "" {
		run.Reason = reason
		return run
	}
	var body struct {
		Source string `json:"source"`
	}
	switch {
	case reply.Status != StatusHandoff:
		run.Reason = readReplyReason(reply)
	case json.Unmarshal(reply.Result, &body) != nil || body.Source == "":
		run.Reason = "the logs connector replied handoff without a source"
	case body.Source != link.Config["source"]:
		run.Reason = "the logs connector named source " + body.Source + ", not the source " + link.Config["source"] + " chosen at install"
	default:
		n, err := deps.Logs.Start(ctx, link.DatasetID, body.Source, link.Config["time_field"], now)
		if err != nil {
			run.Reason = "start the log run: " + err.Error()
			return run
		}
		run.Status, run.Version, run.Reason = RunHandoff, 1, fmt.Sprintf("log run %d of %s started", n, body.Source)
	}
	return run
}

func callApp(ctx context.Context, deps ConnectorDeps, link *ConnectorLink, req ConnectorRequest) (reply ChannelReply, reason string) {
	key, err := deps.Keys.GetSecret(ctx, SigningKeyName(deps.Stage, link.AppID))
	if err != nil {
		return ChannelReply{}, "read signing key: " + err.Error()
	}
	body, err := json.Marshal(req)
	if err != nil {
		return ChannelReply{}, "encode connector request: " + err.Error()
	}
	timeout := deps.Timeout
	if timeout <= 0 {
		timeout = ConnectorTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	raw, err := deps.Invoker.InvokeApp(callCtx, link.Target, SignedCall{Body: body, Signature: SignBody(key, body), Key: IdempotencyKey(req.RunID, 1)})
	reply, err = checkReply(raw, err)
	if err != nil {
		return ChannelReply{}, wrapCall(err, req.RunID).Error()
	}
	return reply, ""
}

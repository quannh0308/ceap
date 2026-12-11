# Design Document: Apps that bring data

## Overview

A connector is an app Lambda (milestone 15 stack) that the Scheduler calls
with a signed request. The request carries a presigned POST for a new dataset
version. The connector fetches its source and uploads the file; the existing
S3 event starts `ceap-<stage>-ingest`. The core owns the schedule, the lock
and the dataset versions.

## Architecture

```mermaid
flowchart LR
  SCH[Scheduler ceap-stage-app-id-dataset] --> TRIG[cmd/api connector trigger]
  TRIG --> LOCK[(state table CONNECTOR# lock)]
  TRIG --> PRE[dataset presigned POST]
  TRIG -->|signed| CON[app Lambda]
  CON --> SRC[source https URL]
  CON --> LAND[(landing bucket)]
  LAND --> ING[ceap-stage-ingest]
```

## Components and Interfaces

```go
type ConnectorRequest struct {
    Contract         int
    RunID, DatasetID string
    Version          int
    Upload           UploadTarget // presigned POST: url and form fields
    MaxBytes         int64        // the stage's ingest size limit
    Config           map[string]string
}

func TriggerConnector(ctx context.Context, deps ConnectorDeps, appID, datasetID string, now time.Time) (ConnectorRun, error)
```

`TriggerConnector` takes the lock, creates a dataset version in
`PENDING_UPLOAD`, presigns the upload and calls the app once, signed, through
the channel contract's `Invoker` (no retries: the next scheduled run is the
retry). It returns the run (id, version, `uploaded` or `failed`, reason) and
records it on the connector link. A failed run marks its version `FAILED`
with the reason, only while the version is still `PENDING_UPLOAD`. The lock
is released when the run ends and expires after 1 hour if a run dies.

A connector in the manifest names its schedule and runtime:
`connectors: [{name, schedule: rate(...) | cron(...), runtime: lambda, handler}]`.

`csv-url-connector` is a Go handler that streams the URL into the presigned
POST with a size cap. It spools the file to the Lambda's temp folder (capped
at `MaxBytes`), so the POST carries a `Content-Length` as S3 needs. Its HTTP
client reaches only the URL's host, and only when that host is in the
manifest's network permissions (`raw.githubusercontent.com` in this first
version); enabling the connector checks the same rule, and the upload client
reaches only the presigned POST's host. A redirect to any other host fails.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Connector link | `CONNECTOR#<datasetId>` | `APP#<appId>` | schedule, target, config, enabledBy, lastRunId, lastStatus, lastReason |
| Connector lock | `CONNECTOR#<datasetId>` | `LOCK` | runId, expiresAt |

The connector items have their own partition, so the API role can delete
them (`dynamodb:LeadingKeys` `CONNECTOR#*`) without being able to delete a
dataset version.

## Correctness Properties

1. For any number of concurrent triggers, at most one run per dataset holds
   the lock. (Requirements 2.2)
2. For any failed run, the dataset's latest `READY` version is unchanged.
   (Requirements 2.3)

## Error Handling

| Condition | Behaviour | Status |
|---|---|---|
| Lock held | trigger skipped | none |
| Source unreachable | version `FAILED` with reason | dataset status |
| File too large | upload refused by the POST policy | `FAILED` |

## Testing Strategy

- **Go unit:** trigger, lock and failure paths with fakes; the connector
  handler with a local test server.
- **Go property (`rapid`):** one lock holder.
- **CDK assertions:** schedule target and role.
- **Smoke:** a fixture CSV from a test URL reaches `READY`.

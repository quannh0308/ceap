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
    RunID, DatasetID string
    Upload           dataset.PresignedPost
    Config           map[string]string
}

func TriggerConnector(ctx context.Context, deps ConnectorDeps, appID, datasetID string, now time.Time) (string, error)
```

`TriggerConnector` takes the lock, creates a dataset version in
`PENDING_UPLOAD`, presigns the upload and calls the app through
`DispatchAction`'s transport. The lock expires after 1 hour.

`csv-url-connector` is a Go handler that streams the URL into the presigned
POST with a size cap.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Connector link | `DATASET#<id>` | `CONNECTOR#<appId>` | schedule, enabledBy, lastRunId, lastStatus |
| Connector lock | `DATASET#<id>` | `CONNECTOR#LOCK` | runId, expiresAt |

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

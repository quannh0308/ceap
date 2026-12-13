# Design Document: Long work off the API path

## Overview

A standard SQS queue with a dead-letter queue sits between the callers
(API, Scheduler) and a new worker Lambda. The worker reuses the connector
trigger code from milestone 16, now without the 29-second budget.

## Architecture

```mermaid
flowchart LR
  API[API Lambda] -->|202| USER[person or agent]
  API --> Q[(work queue)]
  SCH[Scheduler] --> Q
  Q --> W[worker Lambda]
  Q -. 3 failures .-> DLQ[(dead-letter queue)]
  DLQ --> AL[alarm + failed status]
  W --> APP[connector app Lambda]
  W --> ST[(state table)]
```

## Components and Interfaces

### Work item

```json
{
  "kind": "connector_run",
  "runId": "01M...",
  "appId": "csv-url-connector",
  "datasetId": "online_retail_full",
  "idempotencyKey": "ceap:01M...:0",
  "attempt": 1
}
```

### Routes

```text
POST /apps/{id}/connectors/{datasetId}/runs   -> 202 {runId, status: queued}
GET  /connector-runs/{id}                     -> 200 {runId, status, reason, versions, startedAt, endedAt}
```

### Queue settings

Visibility timeout 15 minutes (above the 10-minute call limit),
`maxReceiveCount` 3, dead-letter retention 14 days, worker batch size 1,
at most 2 workers per queue (the event source maximum concurrency, not reserved concurrency, which a new account with a 10-execution limit cannot grant), worker timeout 12 minutes. A small
Lambda on the dead-letter queue marks the run failed: it is the same
`cmd/worker` binary, deployed a second time as `ceap-<stage>-worker-dlq`
with `CEAP_WORKER_MODE=dead_letter`.

A schedule's work item carries no `runId`; the worker uses the SQS message
id instead, so duplicate deliveries of one scheduled message share one run.
The connector call carries the idempotency key `ceap:<runId>:1` in the
`Idempotency-Key` header. The run route answers 202 once the run item is
`queued` and the message is sent; the dataset's connector `lastRun` also
moves through `queued`, `running`, `uploaded` or `failed`.

`csv-url-connector` now unpacks a source whose path ends in `.gz`, and its
own HTTP budget is 9 minutes. The full UCI file (93 MB as CSV) is hosted
gzip-compressed (15 MB) on the repository's `datasets` branch, so it stays
under the raw host's size limit and out of the `develop` history.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Connector run | `CONNECTOR#<datasetId>` | `RUN#<runId>` | status, reason, appId, startedAt, endedAt, version, attempt; `gsi1pk = CONNECTORRUN#<runId>`, `gsi1sk = RUN` |

A delivery claims the run with a conditional update from `queued` (or from
no item, for a scheduled message) to `running`. Every later delivery of the
same message fails that condition and is acknowledged without work, which
is what keeps one dataset version per work item.

## Correctness Properties

1. For any number of deliveries of one work item, at most one dataset
   version is created. (Requirements 2.2, 4.2)
2. Every connector run ends in `uploaded` or `failed`; none stays
   `running` longer than the visibility timeout. (Requirements 1.3, 2.3)

## Error Handling

| Condition | Behaviour |
|---|---|
| App call fails or the app replies failed | run `failed` with the app's reason, as in milestone 16; the message is not retried, since a retry would create a second version |
| Worker error before the run ends (claim or store error, crash, timeout) | message returns to the queue after the visibility timeout, attempt + 1 |
| Third failure | dead-letter queue, run `failed` `gave_up_after_retries`, alarm on SNS topic `ceap-<stage>-work-alarms` (email, no paging) |
| Lock held by another run | run `failed` with reason `another run for this dataset was in progress` |

## Testing Strategy

- Go unit tests for the worker and the routes; a `rapid` test for
  duplicate deliveries.
- CDK assertions for queue settings, the DLQ alarm and least-privilege
  roles; cdk-nag clean.
- Dev smoke with the full UCI file.

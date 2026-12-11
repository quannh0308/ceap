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
reserved concurrency 2 per stage. A small Lambda on the dead-letter queue
marks the run failed.

## Data Models

| Item | pk | sk | Fields |
|---|---|---|---|
| Connector run | `CONNECTOR#<datasetId>` | `RUN#<runId>` | status, reason, appId, startedAt, endedAt, version |

## Correctness Properties

1. For any number of deliveries of one work item, at most one dataset
   version is created. (Requirements 2.2, 4.2)
2. Every connector run ends in `uploaded` or `failed`; none stays
   `running` longer than the visibility timeout. (Requirements 1.3, 2.3)

## Error Handling

| Condition | Behaviour |
|---|---|
| App call fails | message returns to the queue, attempt + 1 |
| Third failure | dead-letter queue, run `failed` `gave_up_after_retries`, alarm |
| Lock held | message returns with a 60 s delay |

## Testing Strategy

- Go unit tests for the worker and the routes; a `rapid` test for
  duplicate deliveries.
- CDK assertions for queue settings, the DLQ alarm and least-privilege
  roles; cdk-nag clean.
- Dev smoke with the full UCI file.

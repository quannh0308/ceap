# Design Document: Proven under load

## Overview

One structural change (the executor runs in action batches through a
distributed map) and three measurement tools (a data generator, load
tests, game day scripts), plus the SLO alarms.

## Architecture

```mermaid
flowchart LR
  ARB[arbiter] -->|batches of 500<br/>per kind| S3[(S3 batch files)]
  S3 --> DMAP[distributed map<br/>max concurrency per stage]
  DMAP --> EX[executor call per batch]
  EX --> ST[(results)]
  K6[k6 load test] --> API[API]
  API --> CW[CloudWatch SLO alarms] --> SNS[stage topic] --> HOME[attention items]
```

## Components and Interfaces

### Action batches

The arbiter writes its chosen actions as JSON Lines files, one per kind
and batch of 500, under `runs/<runId>/batches/`. The distributed map reads
the manifest of those files. Each item processor calls the executor with
one file; the executor already keeps one result per action, so a retried
batch acts only on the actions without a result.

Stage config:

```json
{ "run": { "maxBatchConcurrency": 10, "batchSize": 500 },
  "glue": { "maxWorkers": 10, "rowsPerWorker": 2000000 } }
```

### Fair share

A per-hour counter per program and channel in the state table; the
arbiter stops assigning a channel to a program once it holds more than
`channelShare` (default 0.5) of the channel's hourly limit while another
program waits.

### Tools

| Tool | Path | Output |
|---|---|---|
| Generator | `jobs/src/ceap_jobs/data/synthetic.py` | CSV or Parquet in the landing bucket |
| Run load test | `make load-run STAGE=dev ROWS=10000000` | duration, cost, errors per step |
| API load test | `loadtest/api.js` (k6) | latency percentiles, errors |
| Game days | `scripts/gameday/*.sh` | before and after notes, undo |

Game day scripts change only the dev stage and refuse any other stage.

## Correctness Properties

1. For any batch retried any number of times, each action has at most
   one result. (Requirement 1.2)
2. The sum of actions over all batches equals the arbiter's chosen
   actions. (Requirement 1.1)
3. No program's share of a shared channel goes above `channelShare`
   while another program waits. (Requirement 1.4)

## Error Handling

| Condition | Behaviour |
|---|---|
| Batch fails 3 times | the map records it; the run ends `partially_succeeded` with the failed batch count |
| Map concurrency reached | batches wait in the map |
| Game day run on a non-dev stage | script exits before any change |

## Testing Strategy

- Go and Python unit tests; property tests for the three properties.
- CDK assertions: distributed map settings, alarms, topic.
- The load tests and game days themselves, run once on dev, with results
  in doc 10.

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

## Build notes (differences from this design)

- **Batch files.** Fill batches hold the chosen Auto-fill proposals
  themselves. Ask, Hold, Fix and Route batches hold only action ids,
  because those actions already exist in the state table after
  arbitration; the executor reads just those items. The arbiter writes
  the manifest `runs/<runId>/batches/manifest.json`, which the
  distributed map reads.
- **Retries.** Each batch is tried 3 times. A batch that still fails is
  counted, and the run ends `partially_succeeded` with error code
  `failed_batches` and a message such as "1 of 3 action batches failed
  after 3 tries". The run timeout went from 2,400 s to 3,600 s, since a
  large run now executes many batches after the gap job.
- **One result per action.** A retried batch writes no second action
  item (conditional puts and moves). Auto-fill result rows can be written
  again when a batch is retried after a partial write; the outcomes job
  keeps one row per action, so counts do not change.
- **Gaps per run.** A run acts on at most 100,000 eligible gaps, the
  highest scores first. It no longer fails with `too_many_gaps`; the rest
  stay open for the next run.
- **Glue workers.** The gap job gets `max(2, min(glue.maxWorkers,
  ceil(rows / glue.rowsPerWorker)))` G.1X workers from the dataset
  version's row count. The weekly features job keeps 2 workers: the
  training workflow does not know the row count yet.
- **Fair share.** The share cap applies whenever a channel has a known
  hourly limit (email: 3,600, the SES sandbox rate; app channels: their
  rate limit times 3,600), not only while another program waits. It is a
  per-program, per-hour budget key `BUDGET#<program>#channel:<channel>:<hh>`
  reserved with the other budgets, so it is atomic. A deferred ask gets
  reason `channel_share`. `CEAP_CHANNEL_SHARE` sets the share (default
  0.5).
- **SLO alarms.** The alarms are `ceap-<stage>-slo-availability`,
  `-slo-latency`, `-slo-queue-age-0` and `-slo-dead-letters-0`, all on
  topic `ceap-<stage>-alarms`. The latency alarm watches the p95 of the
  whole HTTP API, not only read routes: per-route metrics would need
  detailed metrics on every route. `GET /alarms` lists the stage alarms in
  ALARM, and the Home page shows each one as an attention item that links
  to Settings.
- **Game day scripts.** `scripts/gameday/<name>.sh dev start|undo`; any
  stage but `dev` exits with code 2 before a change, and `make check`
  tests that. Bedrock is denied by pointing the proposer, API and
  executor functions at a model id Bedrock refuses, not by an IAM deny
  policy: the agent tooling that runs the game days may not change IAM.
  The "app returns 500" game day makes the stage test webhook (the
  outside app of the route and hold smokes) answer 500 through
  `CEAP_TEST_WEBHOOK_STATUS` on the API function. Athena is slowed by
  filling the workgroup with heavy queries over the load test table.

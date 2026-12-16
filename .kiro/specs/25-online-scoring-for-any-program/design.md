# Design Document: Online scoring for any program

> SageMaker was retired in milestone 42. Program models now train in the Glue train job, and no model is routed to SageMaker Serverless.

## Overview

The fraud scorer from milestone 11 becomes a general scorer. Tree models
score in the Go Lambda; anything else goes to SageMaker Serverless
Inference, which also scales to zero. Features are shared through one
feature lookup table written by the batch feature job.

## Architecture

```mermaid
flowchart LR
  REC[new record event] --> SC[scorer Lambda]
  SC --> FT[(feature lookup<br/>DynamoDB)]
  SC -->|tree model| MEM[trees.json in memory]
  SC -->|other model| SLS[SageMaker Serverless]
  SC --> SH[(online scores)]
  BATCH[daily batch score] --> CMP[agreement job]
  SH --> CMP
  WEEK[weekly drift job] --> AT[attention item]
```

## Components and Interfaces

### Program spec

```yaml
rank:
  model: response-propensity
  serving: online   # batch (default) or online
```

### Feature parity

The batch feature SQL is split into a per-record part (computed from the
event) and a per-subject part (aggregates written to the feature lookup
table daily). A shared test feeds the same records to both paths and
compares the vectors.

### Promotion reload

The `ModelPromoted` event (milestone 10) is sent to the scorer, which
drops its cached model; a 5-minute cache TTL is the fallback.

## Data Models

| Item | Where | Key | Fields |
|---|---|---|---|
| Feature row | DynamoDB `ceap-<stage>-features` | program, subject | features, asOf |
| Online score | Iceberg `ceap.online_scores` | program, day, subject | score, modelVersion, shadow |
| Drift | Iceberg `ceap.drift` | program, week, feature | psi |

## Correctness Properties

1. For any record, online and batch feature vectors are equal.
   (Requirement 1.4)
2. A program never leaves shadow unless the agreement rule holds.
   (Requirement 2.2)

## Error Handling

| Condition | Behaviour |
|---|---|
| Feature row missing | score with defaults, flag `cold_subject` |
| Serverless endpoint cold | retry once; batch score is the fallback |

## Testing Strategy

- Go tests for the scorer and cache reload; Python tests for the split
  feature job; the shared parity test.
- Dev: shadow the response model for a day of replayed Olist events.

## Build vs spec

What was built differs from the design above in these ways:

- **One table.** Feature rows (`FEATURES#<program>` / `SUBJECT#<subject>`),
  shadow scores (`ONLINE#<program>#<day>`), the daily agreement
  (`AGREEMENT#<program>` / `DAY#<day>`) and drift (`DRIFT#<program>` /
  `WEEK#<day>`) live in the state table, not in a separate
  `ceap-<stage>-features` table or the Iceberg tables `online_scores` and
  `drift`. The tech steering keeps one DynamoDB table, and the Glue role
  may write only these key prefixes.
- **The batch score job owns the split.** For a program with
  `rank.serving: online`, the daily score job writes each subject's batch
  vector as its feature row, then compares the day's shadow scores with the
  batch scores. The scorer lays fields sent with the record over the row.
  Both paths use the same zero default for a missing value, which is the
  parity rule the tests pin.
- **Reload.** The scorer checks the champion pointer every 60 seconds per
  model, inside the 5-minute rule. The `ModelPromoted` rule to the scorer
  is not wired; `ChampionCache.Drop` exists for it.
- **Serverless path.** A champion with an `endpoint` field goes to an
  injected SageMaker client with one retry; the Lambda wires no client yet,
  because no non-tree model exists, so such a call fails and the batch
  score stays the fallback. No endpoint is deployed.
- **Drift** runs in the score job on Mondays or with `--drift`, against
  the training feature table, and sends a `ModelDrifted` attention item.
- **Leaving shadow** is not automatic: the agreement record says whether
  the rule holds; a `live` flag on `PROGRAM#<id>` / `ONLINE` turns it off.
- **Drift on the Candidates tab.** `GET /programs/{id}/candidates`
  carries `drift`, the newest `DRIFT#<program>` week with each feature's
  PSI, sorted highest first, and `drifted` above 0.2. The tab shows it as a
  table when the program has a model.
- **Online cost in the preview.** For `rank.serving: online` the preview's
  `cost.online` holds `scoresPerMonth` (as many new records a month as the
  dataset holds now) and `usdPerMonth`: Lambda requests at $0.20 per
  million, a 512 MB, 20 ms score at the arm GB-second price, and one
  DynamoDB read ($0.125 per million) and one shadow write ($0.625 per
  million), about $1.08 per million scores. It is kept out of `cost.usd`,
  which is the cost of the run. The GUI adds an "Online scoring" tile and
  the CLI adds it to the cost line.

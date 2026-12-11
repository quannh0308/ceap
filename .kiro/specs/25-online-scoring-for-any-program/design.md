# Design Document: Online scoring for any program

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

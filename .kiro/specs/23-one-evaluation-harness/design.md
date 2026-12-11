# Design Document: One evaluation harness

## Overview

One registry, one scoring job and one promotion rule for three kinds of
candidates. The XGBoost path from milestone 10 is refactored to register
its versions here.

## Architecture

```mermaid
flowchart LR
  SET[evaluation set job] --> ES[(eval sets<br/>Iceberg, frozen)]
  CAND[candidate: model / prompt / fill method] --> SCORE[scoring job]
  ES --> SCORE --> SC[(scorecards)]
  SC --> GATE{beats champion offline?}
  GATE -->|yes| ARM[challenger arm in runs]
  ARM --> RO[readout: champion, challenger, holdout]
  RO --> PROMO{beats champion live?}
  PROMO -->|yes| CH[champion pointer]
```

## Components and Interfaces

### Candidate record

```json
{
  "program": "catalog-fill",
  "kind": "fill_method",
  "id": "app:rag-enrich/grounded@prompt-3",
  "status": "offline_passed",
  "scorecard": {"accuracy": 0.91, "ci95": [0.88, 0.93], "costPerAction": 0.0004, "p95Ms": 820},
  "evalSet": "catalog-fill/2027-01-15/v1"
}
```

### Scoring job

A Glue Python job (or a Step Functions map over Lambda for app methods)
runs the candidate on every row of the set, writes one row per record to
`ceap.eval_results`, then computes the scorecard with a bootstrap of 1,000
draws.

### Challenger arm

The arbiter assigns a treated gap to champion or challenger by a stable
hash of the subject and the program, so a subject stays in one arm. The
holdout share is applied first and is not touched.

## Data Models

| Item | Where | Key | Fields |
|---|---|---|---|
| Evaluation set | Iceberg `ceap.eval_sets` | program, set id | rows, truth, frozenAt |
| Eval result | Iceberg `ceap.eval_results` | set id, candidate, subject | prediction, correct, cost, ms |
| Candidate | state table `CANDIDATE#<program>` | `<kind>#<id>` | status, scorecard, liveArm |
| Champion | state table `CANDIDATE#<program>` | `CHAMPION#<kind>` | candidate id, promotedAt |

## Correctness Properties

1. For any candidate, no evaluation row was in its training data.
   (Requirement 1.2)
2. For any assignment, the holdout share stays within 1 point of target
   with a challenger arm present. (Requirement 3.1)
3. A frozen evaluation set gives the same scorecard on re-run for a
   deterministic candidate. (Requirement 1.1)

## Error Handling

| Condition | Behaviour |
|---|---|
| Too few rows for a set | no set; the Candidates tab says how many are needed |
| Candidate fails on some rows | rows count as wrong; the failure rate shows on the scorecard |

## Testing Strategy

- Python tests for sets, bootstrap and scorecards; Go tests for arm
  assignment and the promotion rule; property tests for the three
  properties.
- Dev: score exact-match fill and grounded Enrich on one set; that is
  Gate C.

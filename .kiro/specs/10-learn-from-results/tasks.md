# Implementation Plan: Learn from results

## Overview

Add a `rank` block to programs, build point-in-time features, train and
evaluate XGBoost in SageMaker, and promote only better models. Then score
gaps daily and show the model lift in the readout. Each task is one commit
with its tests.

## Tasks

- [x] 1. Add the `rank` block to the program spec
  - [x] 1.1 Add `Rank` to `services/internal/act/program` with the default
    `min_lift` of 0.02
  - [x] 1.2 Add `validateRank` with the features file check and the
    `ModelOwners` interface for the 422 owner check
  - [x] 1.3 Table tests for valid, missing file and owned-model cases; extend
    the round-trip property test with a `rank` block
  - [x] 1.4 Add `rank` to `programs/review-request/program.yaml` with the
    `response-propensity` model and `features.sql`
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5_

- [x] 2. Build point-in-time features
  - [x] 2.1 Add `join_as_of`, `attach_labels` and `build_features` in
    `ceap_jobs.features`, dropping PII columns
  - [x] 2.2 Write the cutoff time and dataset versions to the job output
  - [x] 2.3 Unit tests on the Olist fixture with `local[2]` Spark
  - [x] 2.4 `hypothesis` property test: no feature row uses an event at or
    after its action time
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5, 8.2_

- [x] 3. Train and evaluate in `ceap_jobs.train`
  - [x] 3.1 Add `split_by_time` with 28 validation days and the 500-label
    minimum
  - [x] 3.2 Add `value_at_budget` and `evaluate_candidate`, with the rule
    order as champion when none exists
  - [x] 3.3 Write `model.json` and `metrics.json`, including `replayAuc`
  - [x] 3.4 Unit tests for each function on a small frame
  - _Requirements: 3.3, 3.4, 3.5, 4.1, 4.2, 4.3, 4.4_

- [x] 4. Decide promotion
  - [x] 4.1 Add `decide_promotion` returning `champion` or `rejected`
  - [x] 4.2 Unit tests at, above and below `min_lift`
  - [x] 4.3 `hypothesis` property test: lift below `min_lift` is never
    promoted
  - _Requirements: 5.2, 5.3, 8.3_

- [x] 5. Checkpoint: make check green

- [x] 6. Add the model registry in `services/internal/models/model`
  - [x] 6.1 Add `Registry` with `GetChampion` and `ListVersions` over the
    `MODEL#<name>` items (a narrow `DynamoReader`, there is no `store.Client`) and the `CHAMPION` pointer
  - [x] 6.2 Add `describeModel` and the 404 for unknown names
  - [x] 6.3 Table tests with a fake `store.Client`
  - [x] 6.4 `rapid` property test: at most one champion per model after any
    sequence of promotions
  - _Requirements: 5.1, 5.4, 5.5_

- [x] 7. Add the model routes
  - [x] 7.1 Add `GET /models/{name}` and `POST /models/{name}/train` to
    `api/openapi.yaml` and regenerate the server
  - [x] 7.2 Add handlers in `services/internal/platform/api` with a `WorkflowStarter`
    interface and the 409 for a running training
  - [x] 7.3 Handler tests for 200, 202, 404 and 409
  - _Requirements: 3.2, 5.4, 5.5_

- [x] 8. Create the `ceap-<stage>-ml` stack with the training workflow
  - [x] 8.1 Add the stack to the CDK app, then the `ceap-<stage>-train` state machine with the champion
    read, features job, training job, metrics read and transactional write
  - [x] 8.2 Emit `ModelPromoted` on promotion; add the weekly schedule per
    program
  - [x] 8.3 Add the SageMaker role limited to the artifacts bucket
  - [x] 8.4 CDK assertion tests and `cdk-nag` for the stack
  - _Requirements: 3.1, 3.3, 5.1, 5.2, 5.3, 8.6_

- [x] 9. Checkpoint: make check green

- [x] 10. Score gaps in batch
  - [x] 10.1 Add `score_gaps` in `ceap_jobs.score` writing `scores_<program>`
  - [x] 10.2 Add the daily schedule in the ml stack
  - [x] 10.3 Attach `score` and `model_version` to gap rows in the gaps job
  - [x] 10.4 Unit tests for scoring and for gaps with and without scores
  - _Requirements: 6.1, 6.2_

- [x] 11. Use scores in the chooser and the readout
  - [x] 11.1 Add `successChance` and use it in `expectedValue` and
    `rankGaps` in `internal/act/chooser`
  - [x] 11.2 Add the `model` section and the holdout lift at the same ask
    budget to `internal/prove/readout`
  - [x] 11.3 Table tests; `rapid` property test that rule order is kept when
    no champion exists
  - _Requirements: 6.3, 6.4, 7.1, 7.2, 7.3_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80% for
    `services/internal` and `jobs/src`
  - [x] 12.2 Add the training scenario to `make smoke STAGE=dev` and run it (passed on dev: a new response-propensity version became champion)
  - [x] 12.3 Self-review against `code-standards.md`
  - _Requirements: 8.1, 8.4, 8.5, 8.7_

## Notes

- Depends on milestone 8 for `outcomes`, holdout assignment and the readout,
  and on milestone 7 for the chooser rule order and the ask budgets.
- Gate B follows this milestone: the response model must beat the rule at
  the same ask budget in the readout. Measured on the Olist fixture
  (`jobs/tests/train/test_gate_b.py`, fake SageMaker, point-in-time
  features with no leaks): on the 28-day validation window (53 rows,
  K=20) the model scores 0.75 against the rule's 0.85 (lift -11.8%,
  AUC 0.636), so the promotion rule rejects it and it stays a candidate.
  Over six consecutive 28-day windows the model wins five, 0.858 against
  0.733 (lift +17.0%). The windows are small; Gate B is not yet passed.
- Milestone 11 extends `internal/models/model` with an online tree scorer for the
  `fraud-risk` model in `cmd/scorer`.
- The notebook toolkit for tuning and comparison is not part of this
  milestone.

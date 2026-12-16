# Implementation Plan: Stop fraud while checking

## Overview

Add the fraud check program, a pure-Go tree scorer, the online check route,
the Hold executor and the arbiter priority rules. Then wire the batch path
and the loss readout. Each task is one commit with its tests.

## Tasks

- [x] 1. Add the fraud check program
  - [x] 1.1 Add `programs/fraud-check/program.yaml`, `gaps.sql` and
    `features.sql` on dataset `paysim`
  - [x] 1.2 Add the `hold` action fields and their `invalid_program`
    checks to `internal/act/program`
  - [x] 1.3 Table tests for valid and invalid hold settings
  - _Requirements: 1.1, 1.2, 1.3, 1.4_

- [x] 2. Add the tree scorer to `internal/models/model`
  - [x] 2.1 Add `LoadEnsemble` for the XGBoost JSON format and `Predict`
  - [x] 2.2 Unit tests on a two-tree model
  - [x] 2.3 Add a Python test that writes a golden score file for the
    PaySim fixture, and a Go parity test that reads it. The Python side
    is `ceap_jobs.train.trees`, a pure-Python reader of the same XGBoost
    JSON trees (the jobs image has no `xgboost`); `export_trees` turns a
    trained booster into that JSON
  - _Requirements: 2.2, 2.4, 8.3_

- [x] 3. Add the Hold executor
  - [x] 3.1 Add `ExecuteHold` and `ReleaseHold` in `internal/act/executor/hold`
    with `ErrNoResult`, and the `hold` dispatch in `cmd/executor`
  - [x] 3.2 Add `signPayload` and the release webhook call with 3 retries
  - [x] 3.3 Unit tests with fake DynamoDB and a fake webhook server
  - [x] 3.4 `rapid` property test: a hold is never released without a
    result
  - _Requirements: 3.1, 3.3, 3.4, 8.2_

- [x] 4. Checkpoint: make check green

- [x] 5. Add priority rules and the hold budget to `internal/act/arbiter`
  - [x] 5.1 Add `orderAsks` and `admitAsk` with drop of the lowest-priority
    unsent ask
  - [x] 5.2 Add `holdKey` on `BUDGET#<program>#holds` through
    `BudgetStore.Reserve`
  - [x] 5.3 Table tests; `rapid` property test that admitted asks never
    exceed the cap and keep priority order
  - _Requirements: 5.1, 5.2, 5.3, 5.4_

- [x] 6. Add the online check in `cmd/scorer`
  - [x] 6.1 Add `POST /programs/{id}/check` to `api/openapi.yaml` and
    regenerate
  - [x] 6.2 Add `Checker.checkPayment` and `buildFraudFeatures`, with the
    60-second champion reload
  - [x] 6.3 Return every `reason` value, and apply `on_error` on failure
  - [x] 6.4 Unit tests for each reason with fakes
  - _Requirements: 2.1, 2.2, 2.5, 2.6, 3.1, 3.2_

- [x] 7. Ask the account holder and capture results
  - [x] 7.1 Send one Ask through the Ask executor when a hold is written
  - [x] 7.2 Accept `confirm`, `deny` and `timeout` in `CaptureResult`, with
    a conditional write that returns 409 on a second result
  - [x] 7.3 Create a one-time Scheduler timer at `max_hold_hours` that
    invokes `cmd/executor` with a timeout event
  - [x] 7.4 Unit tests for each answer and the 409
  - _Requirements: 4.1, 4.2, 4.3, 4.4, 4.5_

- [x] 8. Checkpoint: make check green

- [x] 9. Add the batch path
  - [x] 9.1 Run `score_gaps` for `fraud-check` and skip payments with an
    online decision
  - [x] 9.2 Send batch holds through arbitration and execution
  - [x] 9.3 Unit tests on the PaySim fixture with `local[2]` Spark
  - _Requirements: 6.1, 6.2, 6.3_

- [x] 10. Add loss and friction to the readout
  - [x] 10.1 Add treated and held-out loss and friction per 1,000 payments
    to `internal/prove/readout`
  - [x] 10.2 Add the counts of released, kept and timed-out holds
  - [x] 10.3 Unit tests; extend the holdout share property test to 5%
  - _Requirements: 7.1, 7.2, 7.3_

- [x] 11. Add the scorer to the control stack
  - [x] 11.1 Add the scorer Lambda, its route with the Cognito authorizer,
    and the timer schedule group to `ceap-<stage>-control`
  - [x] 11.2 CDK assertion tests and `cdk-nag`
  - _Requirements: 2.3, 8.6_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80%
  - [x] 12.2 Add the fraud scenario to `make smoke STAGE=dev`, run it, and
    check p95 latency of `check` is at most 300 ms (passed on dev: a known
    fraud payment is held and released on confirm, `check` p95 within 300 ms)
  - [x] 12.3 Self-review against `code-standards.md`
  - _Requirements: 2.3, 8.1, 8.4, 8.5, 8.7_

## Notes

- Depends on milestone 10 for the `fraud-risk` model, the registry and
  `ceap_jobs.score`, on milestone 7 for the Ask executor, people budgets and
  result capture, and on milestone 8 for the holdout and readout.
- Online features use only request fields. Payment history features are a
  later change.
- Milestone 13 shows holds and their status in the GUI results page.

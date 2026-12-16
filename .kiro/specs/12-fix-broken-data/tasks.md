# Implementation Plan: Fix broken data

## Overview

Add the taxi fixture and load job, find broken partitions, and add the Fix
and Route executors with their budgets, result capture and connect checks.
End with the time-to-fix readout and the smoke scenario. Each task is one
commit with its tests.

## Tasks

- [x] 1. Add the taxi fixture and load job
  - [x] 1.1 Add `generate_taxi_trips` to `ceap_jobs.data` with one missing
    and one short day, and commit the fixture
  - [x] 1.2 Add `load_taxi_partition` to `ceap_jobs.ingest` with an Iceberg
    partition overwrite
  - [x] 1.3 Unit tests with `local[2]` Spark
  - [x] 1.4 `hypothesis` property test: a double load equals a single load
  - _Requirements: 3.3, 8.3_

- [x] 2. Find broken partitions
  - [x] 2.1 Add `find_broken_partitions` and `trailing_median` to
    `ceap_jobs.gaps`
  - [x] 2.2 Add `programs/data-fix/program.yaml` and `gaps.sql`
  - [x] 2.3 Unit tests for `missing` and `short`, and a rerun test that the
    same day gives the same gaps
  - _Requirements: 1.1, 2.1, 2.2, 2.3_

- [x] 3. Validate the fix and route actions
  - [x] 3.1 Add `fix` and `route` action fields to `internal/act/program`
  - [x] 3.2 Add the `job_not_allowed` check after stage resolution
  - [x] 3.3 Table tests for valid and invalid specs
  - _Requirements: 1.2, 1.3, 1.4_

- [x] 4. Checkpoint: make check green

- [x] 5. Add the Fix executor
  - [x] 5.1 Add `runFix` in `internal/act/executor/fix` with the
    `FIX#<program>#<subject>` attempt item and the stuck-start recovery
  - [x] 5.2 Add the `JobRunner` Glue adapter in `cmd/executor`
  - [x] 5.3 Unit tests for new, repeated and stuck attempts
  - [x] 5.4 `rapid` property test: one run at most per action and attempt
  - _Requirements: 3.1, 3.2, 8.2_

- [x] 6. Add the rerun budgets
  - [x] 6.1 Add `rerunKeys` and `BudgetStore.Release` to `internal/act/arbiter`
  - [x] 6.2 Log `rerun_budget_full` and keep the gap for the next run
  - [x] 6.3 Table tests; `rapid` property test that counters never exceed
    2 running and 10 per day
  - _Requirements: 3.4, 3.5, 4.4_

- [x] 7. Capture Glue job results
  - [x] 7.1 Add `captureJobState` to `internal/act/result`
  - [x] 7.2 Start the next attempt or fall through to Route in
    `internal/act/chooser`
  - [x] 7.3 Unit tests for each Glue state and for the fall-through
  - _Requirements: 4.1, 4.2, 4.3_

- [x] 8. Checkpoint: make check green

- [x] 9. Add the Route executor
  - [x] 9.1 Add `routeGap` with the signed webhook and the 3 retries
  - [x] 9.2 Add `ToolCaller` over the MCP Go SDK client and
    `renderArguments` with the `allowedTools` check
  - [x] 9.3 Unit tests with an HTTP test server and an in-memory MCP server
    that exposes `create_issue`
  - _Requirements: 5.1, 5.2, 5.3, 5.4, 5.5_

- [x] 10. Connect Fix and Route
  - [x] 10.1 Extend `PUT /programs/{id}/actions` for `fix` and `route`, with
    the test calls and secrets in Secrets Manager
  - [x] 10.2 Save a failed executor as disabled with its reason
  - [x] 10.3 Handler tests for success, failure and secret redaction
  - _Requirements: 6.1, 6.2, 6.3, 6.4_

- [x] 11. Add the infrastructure and the readout
  - [x] 11.1 Add `ceap-<stage>-taxi-load` to the data stack, and the Glue
    state rule and dev-only `POST /test/webhook` to the control stack
  - [x] 11.2 CDK assertion tests and `cdk-nag`
  - [x] 11.3 Add time to fix and `closed_by` counts to `internal/prove/readout`,
    with unit tests, and the `time_to_fix` measure in the outcomes job
  - _Requirements: 7.1, 7.2, 8.6_

- [x] 12. Final checkpoint
  - [x] 12.0 Dispatch `route` in `cmd/executor` and the run workflow, carry
    the gap's `reason`, `rows` and `expected_rows` onto the route action, and
    claim `ROUTE#<program>#<subject>` / `DAY#<day>` so a gap is routed at
    most once per day
  - [x] 12.1 `make check` green with coverage at or above 80%
  - [x] 12.2 Add the fix and route scenarios to `make smoke STAGE=dev` and
    run them (passed on dev: `SCENARIO=fix` reran the missing partition and
    `SCENARIO=route` routed the gap once with its row counts)
  - [x] 12.3 Self-review against `code-standards.md`
  - _Requirements: 8.1, 8.4, 8.5, 8.7_

## Notes

- Depends on milestone 8 for the run flow, holdout and readout, and on
  milestone 7 for `PUT /programs/{id}/actions`, the chooser fall-through and
  result capture. It does not wait for Gate B.
- Route reuses the signed webhook format from the milestone 11 release
  webhook.
- Milestone 13 adds GUI forms for the Fix and Route executor configs.

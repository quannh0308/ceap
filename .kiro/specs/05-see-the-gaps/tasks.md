# Implementation Plan: See the gaps

## Overview

Build the gap job first, then the chooser and the preview totals, then the
workflow and the routes that start and read a dry run. Each task ships with
its tests and keeps `make check` green.

## Tasks

- [x] 1. Add the Iceberg tables and the Firehose stream
  - [x] 1.1 Define `gaps` and `actions` with their partitions in
    `ceap-<stage>-data`
  - [x] 1.2 Add Firehose stream `ceap-<stage>-actions` into `actions`
  - [x] 1.3 CDK assertion tests and `cdk-nag`
  - _Requirements: 2.4, 4.4, 7.5_

- [x] 2. Find gaps in the Glue job
  - [x] 2.1 Add `snapshot_dataset`, `render_gap_sql` and `compute_gap_id` in
    `jobs/src/ceap_jobs/gaps`
  - [x] 2.2 Add `find_gaps` with the output column check and dedup by gap id
  - [x] 2.3 Unit tests on the catalog fixture with a local Spark session
  - _Requirements: 2.1, 2.2, 2.3_

- [x] 3. Apply eligibility and write gaps
  - [x] 3.1 Add `apply_eligibility` for exclude flags and cooldown
  - [x] 3.2 Add `write_gaps` with overwrite by run id, the summary and
    `GapsFound`
  - [x] 3.3 Add `run` (the job entry point) and the Glue job `ceap-<stage>-gaps` in CDK
  - [x] 3.4 Unit tests with `moto`; property test: the same day gives the
    same gaps
  - _Requirements: 2.4, 2.5, 3.1, 3.2, 3.3, 7.2_

- [x] 4. Checkpoint: make check green

- [x] 5. Add the chooser
  - [x] 5.1 Add `Gap`, `Estimate`, `Estimator`, `Proposal` and
    `ProposeActions` in `services/internal/act/chooser`
  - [x] 5.2 Mark kinds with no estimator `executor_missing`; propose `none`
    when nothing applies; stop above 100,000 gaps
  - [x] 5.3 Table tests for spec order, fall-through and the limit
  - [x] 5.4 Property test: the proposal is the first action that applies
  - _Requirements: 4.1, 4.2, 4.3, 4.6_

- [x] 6. Add the preview totals
  - [x] 6.1 Add `SummarizePreview` with counts, holdout estimate, budget
    days and the 20-gap sample
  - [x] 6.2 Add the cost from Glue DPU-seconds and Athena bytes
  - [x] 6.3 Table tests; property test that the counts add up
  - _Requirements: 5.1, 5.2, 5.3, 5.4, 5.5_

- [x] 7. Add the `choose` handler
  - [x] 7.1 Read eligible gaps through Athena in `services/cmd/arbiter`
  - [x] 7.2 Send proposals to Firehose in batches of 500 with 3 retries
  - [x] 7.3 Store the preview and emit `ActionsChosen`
  - [x] 7.4 Tests with fake Athena, Firehose, DynamoDB and EventBridge,
    including a check that no Action item is written
  - _Requirements: 4.4, 4.5_

- [x] 8. Checkpoint: make check green

- [x] 9. Add the run store and the state machine
  - [x] 9.1 Add `RunStore` and GSI `gsi1` in `services/internal/platform/store`
  - [x] 9.2 Add state machine `ceap-<stage>-run` with `GapJob`, `Choose`,
    `Complete`, `Fail` and a 1,800 second timeout
  - [x] 9.3 Store tests with a fake client; CDK assertion tests
  - _Requirements: 6.1, 6.2, 6.3_

- [x] 10. Add the routes
  - [x] 10.1 Add `POST /programs/{id}/preview` and `GET /runs/{id}` to
    `api/openapi.yaml` and regenerate
  - [x] 10.2 Add the handlers with 202, 404 and 409 paths and `RunStarted`
  - [x] 10.3 Handler tests with fake store, Step Functions and EventBridge
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 5.1, 5.6_

- [x] 11. Add `ceap preview`
  - [x] 11.1 Start, poll every 5 seconds and print the text block
  - [x] 11.2 Tests against a test HTTP server
  - _Requirements: 5.7_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green, with coverage at 80% or more
  - [x] 12.2 `make smoke STAGE=dev`: dry run of catalog-fill on the catalog
    fixture; gap count equals the fixture's known count (run 2026-12-13 on dev:
    TestDryRunOfCatalogFillFindsTheKnownGaps passed in 617 s, 57 gaps as in
    fixtures/known_gaps.json)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.1, 7.3, 7.4, 7.6_

## Notes

- Depends on milestone 2 for `ds_<dataset>`, the `_ingest_day` partition and
  the Athena workgroup, and on milestone 4 for stored program versions and
  the gap SQL contract.
- Milestone 6 registers the `auto_fill` estimator and adds the auto-fill
  step for live runs. Milestone 7 adds expected value to the chooser, the
  `arbitrate` handler and the Ask step. Milestone 8 replaces the holdout
  estimate with the real assignment.
- Milestone 9 maps `list_gaps` and `preview_actions` to these routes.

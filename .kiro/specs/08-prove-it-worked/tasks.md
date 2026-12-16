# Implementation Plan: Prove it worked

## Overview

Add the holdout split to the choose step, measure one outcome per gap in a
daily Glue job, replay answers for review request, and serve the readout
from the API and the CLI. Each task ships with its tests. The milestone ends
with the Gate A smoke scenario for catalog fill and review request.

## Tasks

- [x] 1. Assign arms in `internal/act/chooser`
  - [x] 1.1 Implement `AssignArm` and `SplitArms` with table tests for the
    edge shares 0.01 and 0.5
  - [x] 1.2 Property test "holdout share stays within 1 point of target" and
    the stable-arm property
  - _Requirements: 1.1, 1.2, 7.2_

- [x] 2. Keep held-out gaps out of the live path
  - [x] 2.1 Call `SplitArms` in the arbiter `choose` handler for live runs
    and write `held_out` rows with arm `holdout` to `actions`
  - [x] 2.2 Write arm `treated` on all other live rows and add `treated` and
    `holdout` counts to `ActionsChosen`
  - [x] 2.3 Property test "no budget use and no send for held-out gaps" with
    fake budget and executor stores
  - _Requirements: 1.3, 1.4, 1.5, 7.3_

- [x] 3. Add the `outcomes` table and the schema changes
  - [x] 3.1 Add `outcomes` to the data stack and `arm` to `actions`
  - [x] 3.2 CDK assertion tests for the table schemas and partitions
  - _Requirements: 2.1, 7.1_

- [x] 4. Checkpoint: make check green

- [x] 5. Measure outcomes in `ceap_jobs.outcomes`
  - [x] 5.1 Implement `measure_answered` with the 14-day window and the
    `final` flag
  - [x] 5.2 Implement `measure_description` with `closed_by` and the 7-day
    window
  - [x] 5.3 Implement `measure_outcomes`, the `METRICS` map, the
    `metric_not_supported` skip and `write_outcomes` with `MERGE`
  - [x] 5.4 Unit tests on hand-built frames, and property tests "one row per
    run and gap" and "final outcomes do not change"
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.6, 7.1, 7.3_

- [x] 6. Replay answers in `ceap_jobs.outcomes.replay`
  - [x] 6.1 Implement `fit_replay_model` with the time split and `score_auc`,
    and write `model.json` with the AUC
  - [x] 6.2 Implement `draw_answer` with seeded draws and the organic factor,
    and `replay_results` writing source `replay`
  - [x] 6.3 Add `replay` to the Ask executor config and record asks as
    `executed` with channel `replay` and no send
  - [x] 6.4 Property test "replay is deterministic" and unit tests on the
    Olist fixture
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 3.5, 7.3_

- [x] 7. Schedule the daily jobs
  - [x] 7.1 Add Glue jobs `ceap-<stage>-outcomes` and `ceap-<stage>-replay`
    and the schedules `ceap-<stage>-replay-daily` at 01:30 UTC and
    `ceap-<stage>-outcomes-daily` at 02:00 UTC
  - [x] 7.2 Select programs with a live run in the last 30 days
  - [x] 7.3 CDK assertion tests for jobs, schedule and roles, `cdk-nag` clean
  - _Requirements: 2.5, 7.1_

- [x] 8. Checkpoint: make check green

- [x] 9. Build the readout in `internal/prove/readout`
  - [x] 9.1 Implement the Athena `QueryRunner` with positional parameters and
    the 25 s limit
  - [x] 9.2 Implement `BuildReadout`, `computeLift` and the
    `insufficient_data` rule, with intention-to-treat arms
  - [x] 9.3 Add per-kind numbers, answers per 1,000, masked accuracy and
    expected correct rate, budget use and `checkHoldoutShare`
  - [x] 9.4 Table tests with a fake `QueryRunner`, and the lift property
  - _Requirements: 4.1, 4.2, 4.3, 4.4, 4.6, 5.1, 5.2, 5.3, 5.4_

- [x] 10. Serve `GET /programs/{id}/readout`
  - [x] 10.1 Add the route to `api/openapi.yaml` and regenerate the server
  - [x] 10.2 Implement the handler with 404, 400 and 503 cases and tests
  - [x] 10.3 CDK assertion for the route and the read-only grants
  - _Requirements: 4.1, 4.5, 7.1_

- [x] 11. Add `ceap readout` to the CLI
  - [x] 11.1 Print arms, lift, kinds and warnings; `--json` prints the body
  - [x] 11.2 Exit code 2 on `insufficient_data`, with table tests
  - _Requirements: 6.1, 6.2, 6.3_

- [x] 12. Final checkpoint and Gate A
  - [x] 12.1 `make check` green with coverage at 80% or more
  - [x] 12.2 `make smoke STAGE=dev SCENARIO=readout` green for both programs (passed on dev 2026-12-14 in 1,747 s: review-request treated 0/497, holdout 3/45; catalog-fill treated 12/49, holdout 0/8)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.4, 7.5_

## Notes

- Depends on milestone 5 (`gaps`, `actions`, run workflow, chooser),
  milestone 6 (fills, masked accuracy, `results` stream) and milestone 7
  (arbiter, Ask executor, result capture, `EXECUTOR#ask`).
- Gate A passes when task 12 is green. If it fails, the cause is fixed
  before milestone 9 or 10 starts.
- Milestone 9 exposes the readout through the MCP tool `get_readout`.
- Milestone 10 adds the model section and reads `outcomes` for labels.
- Milestone 11 calls `AssignArm` from the online scorer and adds loss and
  friction metrics to `METRICS` and the readout.

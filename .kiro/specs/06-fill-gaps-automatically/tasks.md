# Implementation Plan: Fill gaps automatically

## Overview

Build the scoring math first, then the lookup and the masked check, then
plug the estimator into the chooser. After that, add approval, the executor
and the workflow step. Each task ships with its tests and keeps
`make check` green.

## Tasks

- [x] 1. Add normalization and scoring
  - [x] 1.1 Add `NormalizeValue`, `Candidate` and `ScoreCandidate` in
    `services/internal/act/executor/autofill`
  - [x] 1.2 Add the top-value pick with ties broken by sort order
  - [x] 1.3 Table tests for white space, case, ties and empty input
  - [x] 1.4 Property tests: scores are in [0, 1) and stable; normalization
    is idempotent
  - _Requirements: 1.2, 1.3, 1.4_

- [x] 2. Add the lookup query
  - [x] 2.1 Add `Querier` and `lookupCandidates` with one query per field
    and a join on `ceap.gaps` by run id
  - [x] 2.2 Check the field against the confirmed schema and quote it
  - [x] 2.3 Tests with a fake `Querier`, including `unknown_field`
  - _Requirements: 1.1, 1.5_

- [x] 3. Add the masked check
  - [x] 3.1 Add `CheckMasked` with the seeded sample of up to 1,000 rows
  - [x] 3.2 Subtract the hidden row, score and compare normalized values
  - [x] 3.3 Set `small_sample` below 50 rows and `blocked_low_accuracy`
    below the threshold
  - [x] 3.4 Table tests for the count math; property test that
    `Correct <= Filled <= Masked <= 1000`
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 3.5_

- [x] 4. Checkpoint: make check green

- [x] 5. Plug the estimator into the chooser
  - [x] 5.1 Add `Value` and `Source` to `Estimate` and `Proposal`
  - [x] 5.2 Add `Estimator.EstimateGaps` and register it for `auto_fill`
    in the `choose` handler
  - [x] 5.3 Write live proposals to `runs/<runId>/proposals/<kind>.jsonl`
  - [x] 5.4 Add the `autofill` section to the preview; tests that a dry run
    writes no fill and that low fills fall through to `ask`
  - _Requirements: 2.1, 2.2, 6.1, 6.2_

- [x] 6. Add live runs and approval
  - [x] 6.1 Add `POST /programs/{id}/runs` and `POST /runs/{id}/approve` to
    `api/openapi.yaml` and regenerate
  - [x] 6.2 Add the handlers with the approved-version check, the
    person-only rule and the 201, 403 and 409 paths
  - [x] 6.3 Handler tests with fake store and Step Functions; property test
    that `running` implies an approval
  - _Requirements: 4.1, 4.2, 4.3, 4.4, 4.5_

- [x] 7. Add the `results` stream
  - [x] 7.1 Define Iceberg `results` and Firehose stream
    `ceap-<stage>-results` in `ceap-<stage>-data`
  - [x] 7.2 Add `result.Row` in `services/internal/act/result`
  - [x] 7.3 CDK assertion tests and `cdk-nag`
  - _Requirements: 5.2, 7.5_

- [x] 8. Checkpoint: make check green

- [x] 9. Add the auto-fill executor
  - [x] 9.1 Add `ExecuteFills` and `FillWriter` with the second threshold
    check and deterministic action ids
  - [x] 9.2 Write Action items under a condition, `results` rows and event
    batches of 100; record `skipped_no_executor` kinds
  - [x] 9.3 Add the `auto_fill` dispatch in `services/cmd/executor`
  - [x] 9.4 Tests with a fake writer, including a retried step
  - [x] 9.5 Property test: a fill below the threshold is never written
  - _Requirements: 2.3, 2.4, 5.1, 5.2, 5.3, 5.4, 5.5, 7.2_

- [x] 10. Add the `Execute` step
  - [x] 10.1 Add a `Choice` on mode after `Choose` and the `Execute` step in
    `ceap-<stage>-run`
  - [x] 10.2 Grant the executor role the proposals prefix, the state table
    and the results stream
  - [x] 10.3 CDK assertion tests
  - _Requirements: 5.1, 7.5_

- [x] 11. Add `ceap run` and `ceap approve`
  - [x] 11.1 Add both commands and the `auto_fill` summary line to
    `ceap preview` and `ceap run`
  - [x] 11.2 Tests against a test HTTP server
  - _Requirements: 6.3_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green, with coverage at 80% or more
  - [x] 12.2 `make smoke STAGE=dev`: approve and run catalog-fill live on
    the catalog fixture; masked accuracy at least 0.9, no written fill
    below 0.9 (run 2026-12-13 on dev: TestLiveRunOfCatalogFillWritesOnlyConfidentFills
    passed in 556 s; masked accuracy at least 0.9, results rows equal fills, none below 0.9)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.1, 7.3, 7.4, 7.6_

## Notes

- Depends on milestone 3 for the confirmed schema, milestone 4 for
  `min_confidence` and spec order, and milestone 5 for the chooser, the
  `gaps` and `actions` tables and the run workflow.
- Milestone 7 adds the `arbitrate` step between `Choose` and `Execute` and
  the Ask executor, which picks up gaps that fall through. If milestone 7 is
  built first, it owns the live run and approval routes described here.
- Milestone 8 reads `results` and the masked check into the readout.
- Milestone 10 can replace `ScoreCandidate` with a model score.

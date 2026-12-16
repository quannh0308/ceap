# Implementation Plan: Bring your data

## Overview

Build the fixtures first, then the two Python jobs, then the Go dataset
domain and routes, then the infra that connects them. The milestone ends
with a smoke scenario that uploads the retail fixture and reads its
profile.

## Tasks

- [x] 1. Generate the fixtures
  - [x] 1.1 Write `generate_fixtures` in `jobs/src/ceap_jobs/data` for the
    retail, Olist and PaySim shapes with seed 42
  - [x] 1.2 Plant about 2% empty descriptions in `online_retail.csv`
  - [x] 1.3 Test row counts, column shapes and byte-identical reruns, then
    commit the files to `fixtures/`
  - [x] 1.4 Turn on the 80% coverage gate for `jobs/src`
  - _Requirements: 5.1, 5.2, 5.3, 6.5_

- [x] 2. Write the ingest job
  - [x] 2.1 Write `read_source`, `normalize_column_names` and
    `infer_column_types`, with pytest tests on `local[2]`
  - [x] 2.2 Write `add_ingest_columns` and `write_dataset`, with a rerun
    test against a local Iceberg catalog
  - [x] 2.3 Write `main` with argument parsing and the failure reasons for
    no header, bad encoding and no rows
  - _Requirements: 2.2, 2.3, 2.4, 2.5, 2.6, 6.2_

- [x] 3. Write the profile job
  - [x] 3.1 Write `profile_columns` and `write_profiles`, skipping columns
    that start with `_`, with example tests
  - [x] 3.2 Write the `hypothesis` property test: profile counts add up to
    the row count
  - [x] 3.3 Return row and column counts from `main`
  - _Requirements: 3.2, 3.3, 3.4, 6.2, 6.3_

- [x] 4. Checkpoint: make check green

- [x] 5. Build the dataset domain
  - [x] 5.1 Write `ValidateDatasetID`, `RegisterDataset` and
    `ReadDatasetProfile` in `services/internal/ingest/dataset`, with table tests
  - [x] 5.2 Implement `dataset.Repository` in `services/internal/platform/store`,
    with tests on a fake DynamoDB client
  - [x] 5.3 Write the S3 presigner and the Athena profile reader behind
    their interfaces, with tests on fakes
  - _Requirements: 1.1, 1.3, 1.4, 1.5, 6.1_

- [x] 6. Serve the dataset routes
  - [x] 6.1 Add `POST /datasets`, `GET /datasets/{id}` and
    `GET /datasets/{id}/profile` to `api/openapi.yaml` and regenerate
  - [x] 6.2 Implement the handlers and `mapError` in `services/internal/platform/api`,
    with tests for 201, 400, 404 and 409
  - [x] 6.3 Wire the new clients in `services/cmd/api`
  - _Requirements: 1.1, 1.2, 1.3, 1.5, 4.1, 4.2, 4.3, 4.4, 6.1_

- [x] 7. Add the infra
  - [x] 7.1 Add the Glue jobs `ceap-<stage>-ingest` and
    `ceap-<stage>-profile` to the data stack
  - [x] 7.2 Add the `ceap-<stage>-ingest` state machine and the S3 event
    rule to the control stack, with status updates and catch paths
  - [x] 7.3 Scope IAM for the API Lambda and the Glue role
  - [x] 7.4 Write jest assertion tests and keep `cdk-nag` clean
  - _Requirements: 2.1, 2.6, 3.1, 3.4, 6.4_

- [x] 8. Checkpoint: make check green

- [x] 9. Upload from the CLI
  - [x] 9.1 Add `ceap dataset upload` and `ceap dataset show` to
    `services/cmd/ceap` through `services/internal/platform/client`
  - [x] 9.2 Test the poll loop with a fake clock: `READY`, `FAILED` and the
    15 minute timeout
  - _Requirements: 4.5_

- [x] 10. Download the public data
  - [x] 10.1 Write `download_online_retail` and `convert_online_retail`,
    with a test on a tiny workbook
  - [x] 10.2 Add `make data STAGE=<stage>` and git-ignore the raw folder
  - _Requirements: 5.4, 5.5_

- [x] 11. Add the smoke scenario
  - [x] 11.1 Extend `services/smoke` to upload `fixtures/online_retail.csv`
    as `smoke_retail` and wait for `READY`
  - [x] 11.2 Check 8 columns and 3,000 rows in the profile
  - _Requirements: 6.6_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80% for
    `services/internal` and `jobs/src`
  - [x] 12.2 `make smoke STAGE=dev` green for milestones 1 and 2 (TestHealth and TestUploadRetailFixture passed on dev on 2026-12-13)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 6.1-6.6_

## Notes

- Depends on milestone 1: the stacks, `services/internal/platform/config`,
  `services/internal/platform/client`, the generated server and `services/smoke`.
- Milestone 3 adds the schema proposal step to the `ceap-<stage>-ingest`
  state machine, masks PII in the profile response, and adds
  `PATCH /datasets/{id}/schema`.
- Milestone 5 reads `ceap.ds_<id>` and the planted empty descriptions.
- Milestones 7 and 11 add `make data` downloads for Olist and PaySim.
- New names introduced here: Glue jobs `ceap-<stage>-ingest` and
  `ceap-<stage>-profile`, state machine `ceap-<stage>-ingest`, the S3 key
  prefix `uploads/`, and the dataset statuses.

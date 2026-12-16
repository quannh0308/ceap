# Implementation Plan: Describe a goal

## Overview

Build the spec model and its validation first, because the CLI and the API
share it. Then add storage, the routes, the draft helper and the templates.
Each task ships with its tests and keeps `make check` green.

## Tasks

- [x] 1. Add the spec model and parser
  - [x] 1.1 Add `Spec`, `Action`, `Eligibility`, `Arbitration`, `Rank` and
    `Problem` in `services/internal/act/program`
  - [x] 1.2 Add `parseSpec` and `ParseBundle` with strict keys, defaults and
    size limits
  - [x] 1.3 Add `MarshalSpec`, and table tests for well-formed, malformed and
    unknown-key input with line and column
  - [x] 1.4 Property test: a valid spec survives a round trip
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 7.2_

- [x] 2. Add field rules
  - [x] 2.1 Add `ValidateRules` for name, actions, kinds, methods, channels,
    holdout, priority, budget keys and success metrics
  - [x] 2.2 Return warnings for kinds with no executor yet
  - [x] 2.3 Table tests, one row per rule, and a test that problems are
    sorted by path
  - [x] 2.4 Property test: validation is deterministic
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5, 2.6, 2.7, 2.8, 2.9, 2.10_

- [x] 3. Add gap SQL and schema checks
  - [x] 3.1 Add the SQL token scan for one statement and banned keywords
  - [x] 3.2 Check the `{{dataset}}` placeholder and exclude identifiers
  - [x] 3.3 Add `ValidateAgainstSchema` for dataset and subject
  - [x] 3.4 Table tests, and a property test that a banned keyword outside
    comments and literals is always reported
  - _Requirements: 3.1, 3.3, 3.4, 3.5, 3.6_

- [x] 4. Checkpoint: make check green

- [x] 5. Store program versions
  - [x] 5.1 Add `ProgramStore` with `PutProgramVersion`,
    `GetLatestProgram` and `GetProgramVersion` in `services/internal/platform/store`
  - [x] 5.2 Use a conditional put and zero-padded version keys
  - [x] 5.3 Add `HashBundle`, and tests with a fake DynamoDB client for
    create, same hash, conflict and missing version
  - _Requirements: 4.1, 4.2, 4.5, 4.6_

- [x] 6. Add `POST /programs` and `GET /programs/{id}`
  - [x] 6.1 Add the routes and schemas to `api/openapi.yaml` and regenerate
    the server
  - [x] 6.2 Add the handlers in `services/internal/platform/api`, with 201, 200, 400,
    404, 409 and 413 paths
  - [x] 6.3 Add 409 `schema_not_confirmed` when the dataset has no
    confirmed schema
  - [x] 6.4 Handler tests with a fake store and a fake dataset reader
  - _Requirements: 3.2, 4.1, 4.2, 4.3, 4.4, 4.5_

- [x] 7. Add the templates
  - [x] 7.1 Add `programs/catalog-fill/` and `programs/review-request/` with
    `program.yaml` and `gaps.sql`
  - [x] 7.2 Embed `programs/` in the API binary
  - [x] 7.3 Test that each template passes `ValidateRules`
  - _Requirements: 5.1_

- [x] 8. Checkpoint: make check green

- [x] 9. Add `POST /programs/draft`
  - [x] 9.1 Add `DraftProgram` with the template path and the goal path
  - [x] 9.2 Add `BuildDraftPrompt` over profile, schema and at most 20
    masked rows; retry once on a parse failure
  - [x] 9.3 Add the route, the handler and the 502 and 503 paths
  - [x] 9.4 Tests with a fake `Drafter`, including a test that the prompt
    holds no unmasked PII value and that nothing is stored
  - _Requirements: 5.1, 5.2, 5.3, 5.4, 5.5, 5.6_

- [x] 10. Add the CLI commands
  - [x] 10.1 Add `LoadDir`, `ceap program validate` and
    `ceap program create`
  - [x] 10.2 Print `<path>: <message>` lines and set exit codes
  - [x] 10.3 Tests against a temp folder and a test HTTP server
  - _Requirements: 6.1, 6.2, 6.3_

- [x] 11. Grant access in CDK
  - [x] 11.1 Grant the API Lambda `PutItem` and `Query` on the state table and
    `InvokeModel` on one Bedrock model in `ceap-<stage>-control`
  - [x] 11.2 Assertion tests for the grants; stack passes `cdk-nag`
  - _Requirements: 7.1_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green, with coverage at 80% or more
  - [x] 12.2 `make smoke STAGE=dev`: create catalog-fill on the fixture
    dataset, fetch it, compare hashes, run one real goal draft (run 2026-12-13 on
    dev: TestCreateCatalogFillAndDraftFromAGoal passed in 264 s, hash matched,
    Bedrock goal draft returned)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.1, 7.3, 7.4, 7.5, 7.6_

## Notes

- Depends on milestone 1 for the API, Cognito and the state table, on
  milestone 2 for dataset records and profiles, and on milestone 3 for the
  confirmed schema, the entity key and masking in `internal/platform/llm`.
- Milestone 5 fills the gap SQL placeholders and checks its output columns.
- Milestones 6 and 7 add executors for `auto_fill` and `ask` and remove their
  warnings. Milestone 10 checks `rank.model` against the model registry.
- Milestone 9 maps `draft_program` to `POST /programs/draft`.

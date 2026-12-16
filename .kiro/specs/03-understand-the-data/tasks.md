# Implementation Plan: Understand the data

## Overview

Build the rules and masking first, because the safety property depends on
them. Then add the Bedrock labeler, the proposal flow and the proposer
Lambda, then the confirm route. The milestone ends with one real Bedrock
call in the smoke scenario.

## Tasks

- [x] 1. Detect key and time candidates
  - [x] 1.1 Write `DetectKeyCandidates` and `DetectTimeCandidates` in
    `services/internal/ingest/dataset`
  - [x] 1.2 Table tests on profiles shaped like the retail, Olist and
    PaySim fixtures, including the no-candidate case
  - _Requirements: 1.2, 1.3, 1.4, 1.5_

- [x] 2. Detect PII columns
  - [x] 2.1 Write `DetectPIIColumns` with name parts and value patterns
    (email, phone, Luhn, IPv4)
  - [x] 2.2 Table tests for each pattern and for no false hit on
    `invoice` and `description`
  - _Requirements: 2.1, 2.2_

- [x] 3. Mask values and build the prompt
  - [x] 3.1 Write `MaskValue`, `MaskColumns` and `BuildSchemaPrompt` in
    `services/internal/platform/llm`, with table tests for the masking policy and
    the 20 row and 24,000 character limits
  - [x] 3.2 Write the `rapid` property test: no planted PII value appears in
    the prompt
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 8.2_

- [x] 4. Checkpoint: make check green

- [x] 5. Label with Bedrock
  - [x] 5.1 Write `BedrockLabeler.LabelSchema` with the `propose_schema`
    tool, temperature 0, 20 second timeout and one retry on throttling
  - [x] 5.2 Tests with a fake `Converser`: good output, bad JSON, unknown
    columns, throttling then success, timeout
  - _Requirements: 4.1, 4.4, 4.5, 8.3_

- [x] 6. Merge and store the proposal
  - [x] 6.1 Write `MergeProposal` and `ReuseSchema`, with table tests for
    rule overrides, the PII union and changed columns
  - [x] 6.2 Add `GetDatasetVersion`, `PutSchema` and the Athena
    `RowSampler` (in `services/internal/ingest/dataset`, beside the profile reader),
    with fake-client tests
  - [x] 6.3 Write `ProposeSchema`, with tests that raw rows never reach the
    repository or the logger
  - _Requirements: 2.3, 2.4, 4.2, 4.3, 4.5, 7.1, 7.2_

- [x] 7. Run the proposer after ingest
  - [x] 7.1 Add `services/cmd/proposer` and the Lambda
    `ceap-<stage>-proposer` to the control stack
  - [x] 7.2 Add the `ProposeSchema` state and its catch to
    `ceap-<stage>-ingest`, and `bedrockModelId` to the stage config
  - [x] 7.3 Jest assertion tests for the Lambda, its IAM scope and the new
    state; keep `cdk-nag` clean
  - _Requirements: 1.1, 4.1, 8.4_

- [x] 8. Checkpoint: make check green

- [x] 9. Confirm the schema
  - [x] 9.1 Add `PATCH /datasets/{id}/schema` to `api/openapi.yaml`, add the
    schema block to `GET /datasets/{id}`, and regenerate
  - [x] 9.2 Write `ConfirmSchema` and the handler, with tests for 200, 400
    per field, 404 and 409
  - [x] 9.3 Mask PII columns in `GET /datasets/{id}/profile`, with a test
    that no PII column has `min`, `max` or `topValues`
  - _Requirements: 5.1, 5.2, 5.3, 6.1, 6.2_

- [x] 10. Confirm from the CLI
  - [x] 10.1 Add `ceap dataset confirm <id>` through
    `services/internal/platform/client`, with a fake `Prompter` test for accept and
    edit
  - _Requirements: 5.4_

- [x] 11. Add the smoke scenario
  - [x] 11.1 Extend `services/smoke` to upload the retail fixture as
    `smoke_schema_<yyyymmddhhmm>` and wait for `PROPOSED`
  - [x] 11.2 Check source `llm`, `stock_code`, `invoice_date`, `customer_id`
    in PII and the masked profile, then confirm and expect `CONFIRMED`
  - _Requirements: 8.6_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80% for
    `services/internal` and `jobs/src`
  - [x] 12.2 `make smoke STAGE=dev` green for milestones 1-3, with Bedrock
    model access turned on in the account (run 2026-12-13 on dev: TestHealth,
    TestUploadRetailFixture 381 s and TestProposeAndConfirmRetailSchema 439 s passed)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 8.1-8.6_

## Notes

- Depends on milestone 2: the dataset version item, `dataset.Repository`,
  `ProfileReader`, the `ceap-<stage>-ingest` state machine and the
  `smoke_retail` style upload in `services/smoke`.
- Milestone 4 reuses `internal/platform/llm` masking and prompts for
  `POST /programs/draft`, and reads the confirmed entity key and time
  column as a program's `subject` defaults.
- Milestone 5 hides PII columns in gap previews with the same policy.
- Milestone 9 exposes the schema block through the MCP tool
  `explain_dataset`.
- New names introduced here: `services/cmd/proposer`, Lambda
  `ceap-<stage>-proposer`, state `ProposeSchema`, the schema statuses,
  `CEAP_BEDROCK_MODEL_ID` and stage config `bedrockModelId`.

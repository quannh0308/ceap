# Implementation Plan: Ask the right person

## Overview

Build the chooser, the shared arbiter, the Ask executor and result capture,
then wire them into the run workflow with an approval gate. Each task ships
with its tests. The milestone ends with review request running on the Olist
fixture against the SES mailbox simulator.

## Tasks

- [x] 1. Extend the spec model with action cost and expected response
  - [x] 1.1 Add optional `cost` and `expected_response` to `program.Action`
    with range checks and the default costs per kind
  - [x] 1.2 Add validation table tests and extend the round-trip property
    generator with the new fields
  - _Requirements: 2.5, 7.1_

- [x] 2. Choose one action per gap in `internal/act/chooser`
  - [x] 2.1 Implement `expectedValue`, `rankGaps` and `ChooseAction` with
    tie-break by spec order and the kind `none` case
  - [x] 2.2 Record considered options with EV and reason on the choice
  - [x] 2.3 Table tests for each branch, and the property test "the chosen
    action has the highest EV and EV above 0"
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 7.1_

- [x] 3. Arbitrate budgets in `internal/act/arbiter`
  - [x] 3.1 Implement `budgetKeys` for the shared person key and the
    per-program owner key, with UTC day and 8-day TTL
  - [x] 3.2 Implement the DynamoDB `BudgetStore.Reserve` with one transaction
    and condition per key, and 3 retries on conflict
  - [x] 3.3 Implement `ArbitrateBatch` ordered by priority then EV, and the
    opt-out filter
  - [x] 3.4 Property test "budgets never exceed caps" with concurrent
    goroutines against an in-memory store, plus the all-or-none property
  - _Requirements: 3.1, 3.2, 3.3, 3.4, 3.5, 3.6, 7.2_

- [x] 4. Checkpoint: make check green

- [x] 5. Connect the Ask executor with `PUT /programs/{id}/actions`
  - [x] 5.1 Add the route to `api/openapi.yaml` and regenerate the server
  - [x] 5.2 Implement the handler: store `EXECUTOR#ask`, write the webhook
    secret to Secrets Manager, check approvers against Cognito
  - [x] 5.3 Implement the test call per channel and store `enabled` and
    `reason`
  - [x] 5.4 Handler table tests with fakes for SES, SNS, HTTP and Cognito
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 7.1_

- [x] 6. Send asks in `internal/act/executor/ask`
  - [x] 6.1 Implement contact lookup, `renderAsk` with answer and opt-out
    links, and the three channel senders behind `Sender`
  - [x] 6.2 Implement retry with backoff and the no-retry 4xx rule
  - [x] 6.3 Implement the conditional status update that makes a send
    happen once per action id, and the Firehose action record
  - [x] 6.4 Property test "one send per action id" over repeated invocations
  - _Requirements: 5.1, 5.2, 5.3, 5.4, 5.5, 5.6, 7.3_

- [x] 7. Capture answers in `internal/act/result`
  - [x] 7.1 Implement `SignToken` and `VerifyToken` with expiry, plus the
    tamper property test
  - [x] 7.2 Implement `GET /answer` and `POST /results` for `answer` and
    `opt_out`, with a conditional put of the `#RESULT` item
  - [x] 7.3 Write results to Firehose and emit `ResultCaptured`
  - [x] 7.4 Property test "first answer wins" and handler table tests
  - _Requirements: 6.1, 6.2, 6.3, 6.4, 6.5, 7.3_

- [x] 8. Checkpoint: make check green

- [x] 9. Live runs with an approval gate in the run workflow
  - [x] 9.1 Extend the milestone 5 state machine with mode `live`:
    arbitrate, Map to executor (the milestone 6 gate holds the approval)
  - [x] 9.2 Reuse or build `POST /programs/{id}/runs` and
    `POST /runs/{id}/approve`; add the approvers list and `reject`
  - [x] 9.3 Emit `RunStarted`, `GapsFound`, `ActionsChosen`,
    `ActionsArbitrated` and `RunCompleted` with counts
  - [x] 9.4 CDK assertion tests for the state machine, Lambdas, routes and
    IAM policies, with `cdk-nag` clean
  - _Requirements: 4.1, 4.2, 4.3, 4.4, 4.5, 4.7, 7.1_

- [x] 10. Live columns in `actions` and the `results` stream
  - [x] 10.1 Add the live columns to `actions`, and the stream
    `ceap-<stage>-results` into `results` unless milestone 6 added it
  - [x] 10.2 CDK assertion tests for the stream, the table schemas and roles
  - _Requirements: 5.6, 6.2_

- [x] 11. Track runs from the API and the CLI
  - [x] 11.1 Implement `GET /runs/{id}` with status counts
  - [x] 11.2 Add `ceap run start|approve|status` with table tests
  - [x] 11.3 Add the review request program: `programs/review-request/`
    with `program.yaml`, `gaps.sql` and `templates/`, plus the Olist contacts
    fixture with simulator addresses
  - _Requirements: 4.6, 4.8, 5.1_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at 80% or more
  - [ ] 12.2 `make smoke STAGE=dev SCENARIO=ask` green (not run: needs a verified SES sender in CEAP_SMOKE_SENDER; the dev account has none yet)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.4, 7.5_

## Notes

- Depends on milestone 1 (stacks, Cognito, bus), milestone 4 (spec model
  and validation) and milestone 5 (run workflow, gaps job, eligibility,
  estimator, `actions` stream). Milestone 6 may land first; it owns the
  Auto-fill branch of the executor dispatch.
- Milestone 8 adds holdout assignment before choose and reads `actions` and
  `results` to build the readout.
- Milestone 9 exposes `GET /runs/{id}` and the considered options through
  `list_gaps` and `explain_action`.
- Milestone 10 replaces `expected_response` with model scores in
  `expectedValue`. Milestone 13 adds approval from an agent with a token.

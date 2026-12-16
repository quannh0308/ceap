# Implementation Plan: Let agents help

## Overview

Tag six read operations in the REST contract, generate MCP tools from them,
and serve the tools from `cmd/mcp` over Streamable HTTP and stdio. Two route
extensions and one new route give agents gap pages and action detail. Each
task ships with its tests.

## Tasks

- [x] 1. Tag the read operations in `api/openapi.yaml`
  - [x] 1.1 Add `x-mcp-tool` and `x-mcp-access: read` to the six operations
    in the tool map
  - [x] 1.2 Add `include=profile` to `GET /datasets/{id}`, `include`,
    `limit` and `cursor` to `GET /runs/{id}`, and the route
    `GET /runs/{runId}/actions/{actionId}`
  - [x] 1.3 Regenerate the server and client; contract lint passes
  - _Requirements: 3.1, 4.1, 5.3, 6.1_

- [x] 2. Generate tools in `internal/platform/mcp/gen`
  - [x] 2.1 Implement `LoadTaggedOperations`, `CheckOperations` and
    `RenderTools`, and wire `go generate`
  - [x] 2.2 Table tests for duplicate names, a missing access tag and a write
    access value
  - [x] 2.3 Property test "generation fails for any tagged operation without
    read access"
  - _Requirements: 3.1, 3.2, 3.3, 7.1_

- [x] 3. Call handlers in process from `internal/platform/mcp`
  - [x] 3.1 Implement `NewServer` and `callTool` with error mapping to
    `isError: true`
  - [x] 3.2 Implement `capResult` at 64 KB, `hashArgs` and the log line
  - [x] 3.3 Table test "each MCP tool maps to one API handler", and property
    tests for pass-through, the size cap and the log line
  - _Requirements: 3.4, 3.5, 7.2, 7.3, 8.1_

- [x] 4. Checkpoint: make check green

- [x] 5. Extend the dataset and run routes
  - [x] 5.1 Implement `include=profile` on `GetDataset` with the masked flag
  - [x] 5.2 Implement `include=gaps` paging on `GetRun` with masked subjects,
    and the cursor property test
  - [x] 5.3 Handler table tests with fake Athena and stores
  - _Requirements: 4.1, 4.2, 4.3, 5.3, 5.4_

- [x] 6. Add `GET /runs/{runId}/actions/{actionId}`
  - [x] 6.1 Implement `GetRunAction` from the Action and Result items, with
    EV parts, considered options, the budget decision and the arm
  - [x] 6.2 Return 404 `action_not_found`, and hide answers of PII fields
  - [x] 6.3 Handler table tests
  - _Requirements: 6.1, 6.2, 6.4_

- [x] 7. Wire the remaining tools
  - [x] 7.1 Confirm `draft_program`, `preview_actions` and `get_readout`
    call their handlers unchanged
  - [x] 7.2 In-process MCP test: list six tools, call each with fakes, and
    get `unknown tool` for `start_run` and `approve_run`
  - [x] 7.3 PII property test across all tools on a fixture with planted
    values
  - _Requirements: 1.2, 5.1, 5.2, 6.3, 7.1_

- [x] 8. Checkpoint: make check green

- [x] 9. Serve MCP over HTTP from `cmd/mcp`
  - [x] 9.1 Implement `runLambda` with the stateless Streamable HTTP handler
    and claims from the authorizer context
  - [x] 9.2 Add the Lambda and `ANY /mcp` with the JWT authorizer, the
    throttle and read-only grants to the control stack
  - [x] 9.3 CDK assertion tests for the route, authorizer, throttle, Lambda
    settings and absent write grants, with `cdk-nag` clean
  - _Requirements: 1.1, 1.3, 1.4, 1.5, 8.3_

- [x] 10. Run MCP over stdio
  - [x] 10.1 Implement `runStdio` and `forwardMessage` with logs on standard
    error only
  - [x] 10.2 Add `RefreshTokens` to `internal/platform/client` and save with mode 0600
  - [x] 10.3 Tests with an `httptest` server, a fake Cognito and a missing
    token file; add `make mcp-local`
  - _Requirements: 2.1, 2.2, 2.3, 2.4_

- [x] 11. Final checkpoint
  - [x] 11.1 `make check` green with coverage at 80% or more and the
    `depguard` rule in place
  - [ ] 11.2 `make smoke STAGE=dev SCENARIO=mcp` green (not run: needs a verified SES sender in CEAP_SMOKE_SENDER; the dev account has none yet)
  - [x] 11.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 8.1, 8.2, 8.4_

## Notes

- Depends on milestone 1 (token file, authorizer, `internal/platform/client`),
  milestones 2 and 3 (dataset, profile, schema, masking), milestone 4
  (`POST /programs/draft`), milestone 5 (preview and `GET /runs/{id}`),
  milestone 7 (Action items with considered options) and milestone 8 (arm,
  readout).
- Milestone 13 adds `start_run` and `approve_run` with `x-mcp-access: write`
  and an approval token check, and relaxes `CheckOperations` for that tag.
- Milestone 10 adds the model section to `get_readout` with no tool change.

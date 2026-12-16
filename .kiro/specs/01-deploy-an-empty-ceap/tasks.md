# Implementation Plan: Deploy an empty CEAP

## Overview

Build the repository skeleton, the lint and test gates and CI first, then
the three base stacks, then sign-in and the health endpoint. The milestone
ends with a smoke scenario that calls `GET /health` on a real stage.

## Tasks

- [x] 1. Set up the repository and toolchains
  - [x] 1.1 Add `mise.toml`, `.gitignore` and the top-level `Makefile` with
    `setup`, `check`, `test-go`, `test-py`, `test-infra`
  - [x] 1.2 Create the Go module in `services/`, the uv project in `jobs/`
    and the npm workspace in `infra/`
  - [x] 1.3 Check that `make setup` and `make check` pass on a clean clone
  - _Requirements: 1.1, 1.2, 1.3, 1.5_

- [x] 2. Add lint rules and the coverage gate
  - [x] 2.1 Add `services/.golangci.yml` with `nestif`, `gocognit`, `funlen`,
    `gocritic`, `errorlint`, `revive` and `depguard` for import direction
  - [x] 2.2 Add ruff (`C901`, `PLR1702`, `PLR0915`) and `mypy --strict` to
    `jobs/pyproject.toml`
  - [x] 2.3 Add eslint with `max-depth: 4`, `max-lines-per-function: 40`,
    `complexity: 8` to `infra/`
  - [x] 2.4 Fail `make test-go` below 80% line coverage for
    `services/internal`, and test that each lint rule trips on a sample file
    kept under `testdata/`
  - _Requirements: 7.4, 7.5, 7.6_

- [x] 3. Add CI
  - [x] 3.1 Add `.github/workflows/check.yml` that runs `mise install` and
    `make check` on push and pull request
  - [x] 3.2 Cache Go, uv and npm downloads keyed on lock files
  - _Requirements: 1.4_

- [x] 4. Checkpoint: make check green

- [x] 5. Load and validate config
  - [x] 5.1 Write `services/internal/platform/config` with `LoadConfig` and
    `ValidateStage`, with table tests for valid, invalid and missing values
  - [x] 5.2 Write `infra/lib/stage-config.ts` with `loadStageConfig` and
    `infra/stages/example.json`, with jest tests for defaults and bad stages
  - [x] 5.3 Make `make deploy` and `make destroy` fail fast on a bad `STAGE`
  - _Requirements: 2.1, 2.2, 2.3, 2.4_

- [x] 6. Build the foundation stack
  - [x] 6.1 Add the KMS key, landing and artifacts buckets with TLS-only
    policies and public access blocked
  - [x] 6.2 Add the Cognito user pool and app client, self sign-up off,
    password policy, and the `make admin` target
  - [x] 6.3 Add the monthly budget with 80% and 100% email notifications
  - [x] 6.4 Write jest assertion tests and run `cdk-nag` on the stack
  - _Requirements: 3.2, 3.5, 4.1, 4.2, 7.2, 7.3_

- [x] 7. Build the data and control stacks
  - [x] 7.1 Add the S3 table bucket, namespace `ceap` and the Athena
    workgroup with a 1 GB scan limit
  - [x] 7.2 Add the DynamoDB table, the EventBridge bus, the HTTP API with
    the JWT authorizer and the `cmd/api` Lambda (arm64, 30-day logs)
  - [x] 7.3 Write jest assertion tests and run `cdk-nag` on both stacks
  - _Requirements: 3.1, 3.3, 3.4, 3.5, 6.1, 6.2, 6.3, 6.4, 7.2, 7.3_

- [x] 8. Checkpoint: make check green

- [ ] 9. Serve the health endpoint
  - [x] 9.1 Add `GET /health` to `api/openapi.yaml` and generate
    `services/internal/platform/api/gen`
  - [x] 9.2 Implement `GetHealth` in `services/internal/platform/api` and wire
    `services/cmd/api`, with table tests on the strict server
  - [ ] 9.3 Run `make deploy STAGE=dev` and check `make destroy STAGE=dev`
    removes the stacks (deploy runs on dev and `GET /health` answers 200
    with a token; destroy not run: it would remove the live dev stage)
  - _Requirements: 3.1, 3.6, 5.1, 5.2, 5.3, 5.5_

- [x] 10. Sign in from the CLI
  - [x] 10.1 Write `SignIn`, `SaveTokens` and `LoadTokens` in
    `services/internal/platform/client`, with tests using a fake `Authenticator` and
    `Prompter`
  - [x] 10.2 Add `ceap login` and `ceap health` to `services/cmd/ceap`
  - [x] 10.3 Test the new password challenge, wrong password and missing
    token file paths
  - _Requirements: 4.3, 4.4, 4.5, 5.4_

- [x] 11. Add the smoke scenario
  - [x] 11.1 Write `services/smoke` tests behind the `smoke` build tag
  - [x] 11.2 Add `make smoke STAGE=<stage>`, reading the smoke user from
    `CEAP_SMOKE_EMAIL` and `CEAP_SMOKE_PASSWORD`
  - _Requirements: 7.7_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80%
  - [x] 12.2 `make smoke STAGE=dev` green: 200 with a token, 401 without (TestHealth passed on dev on 2026-12-13; p50 about 0.28 s measured from a client)
  - [x] 12.3 Self-review against `.kiro/steering/code-standards.md`
  - _Requirements: 7.1-7.8_

## Notes

- No earlier milestone. Every later milestone depends on this one.
- Milestone 2 adds Glue jobs to the data stack, the ingest workflow to the
  control stack, dataset routes and the `jobs/src` coverage gate.
- Milestone 9 adds `cmd/mcp`, milestone 10 adds `ceap-<stage>-ml`, and
  milestone 13 adds `ceap-<stage>-web` and `make test-web`.
- New names introduced here: `services/internal/platform/config`,
  `services/internal/platform/client`, `services/internal/platform/api/gen`,
  `services/smoke`, `make admin`.

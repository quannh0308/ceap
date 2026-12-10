# Implementation Plan: Run it from the GUI

## Overview

Scaffold the React GUI and the web stack, add the list routes, then build
one page per onboarding stage. Finish with approval tokens and the MCP write
tools, and the GUI end to end test. Each task is one commit with its tests.

## Tasks

- [x] 1. Scaffold the GUI and `make test-web`
  - [x] 1.1 Create `web/` with Vite, React 18, TypeScript, TanStack Query,
    `eslint` rules from `code-standards.md` and `vitest`
  - [x] 1.2 Generate the client in `web/src/api/` from `api/openapi.yaml`
  - [x] 1.3 Add `make test-web` to `make check` with an 80% coverage floor
  - _Requirements: 10.3, 10.4_

- [x] 2. Add the web stack and sign-in
  - [x] 2.1 Create `ceap-<stage>-web` with the private bucket, origin access
    control, the headers policy and the deployment of `web/dist`
  - [x] 2.2 Add the `ceap-<stage>-web` user pool client with PKCE and the
    hosted UI domain, and set API CORS to the CloudFront domain
  - [x] 2.3 Add `startPkceSignIn`, `finishPkceSignIn` and `useSession` with
    in-memory tokens, and the home page with `GET /health`
  - [x] 2.4 CDK assertion tests, `cdk-nag`, and unit tests for the helpers
  - _Requirements: 1.1, 1.2, 1.3, 1.4, 1.5, 1.6, 10.5_

- [x] 3. Add the list routes
  - [x] 3.1 Add `GET /datasets`, `GET /programs` and
    `GET /programs/{id}/runs` to `api/openapi.yaml` and regenerate
  - [x] 3.2 Add the handlers in `internal/api` with page size 20
  - [x] 3.3 Handler tests with a fake store
  - _Requirements: 2.2, 3.4, 6.4_

- [x] 4. Checkpoint: make check green

- [x] 5. Build the data pages
  - [x] 5.1 Add the dataset list and upload pages with status polling
  - [x] 5.2 Add the profile and column table page with the schema PATCH
  - [x] 5.3 Add `maskPiiCells` and use it in every table
  - [x] 5.4 Component tests with `msw`, including a test that no PII value
    is rendered
  - _Requirements: 2.1, 2.2, 2.3, 2.4, 2.5_

- [x] 6. Build the goal page
  - [x] 6.1 Add the template picker and goal box that call
    `POST /programs/draft`
  - [x] 6.2 Add the side-by-side form and YAML editors with `programToYaml`
    and `yamlToProgram`
  - [x] 6.3 Show validation problems from `POST /programs` by field
  - [x] 6.4 Component tests and a round-trip test for the editors
  - _Requirements: 3.1, 3.2, 3.3_

- [x] 7. Build the preview and connect pages
  - [x] 7.1 Add the preview page with polling every 5 seconds and the
    disabled executor warnings
  - [x] 7.2 Add the `ask`, `fix` and `route` forms with write-only
    secrets and test results
  - [x] 7.5 Add the `hold` form: `PUT /programs/{id}/actions` takes a `hold`
    field (release webhook `url` and write-only `secret`), tests the URL and
    stores the `webhook` channel of the `EXECUTOR#hold` item milestone 11
    reads
  - [x] 7.3 Save budget and holdout changes as a new version, and
    approvers in the `ask` config
  - [x] 7.4 Component tests for each form and each warning
  - _Requirements: 4.1, 4.2, 4.3, 5.1, 5.2, 5.3, 5.4, 5.5_

- [x] 8. Checkpoint: make check green

- [x] 9. Build the approve and results pages
  - [x] 9.1 Add the run page with Approve and Reject and the 403 state
  - [x] 9.2 Add the results page with the run list and the readout, with
    model, hold and fix sections when present (the hold section reads the
    readout `fraud` section and the fix section reads `timeToFix`)
  - [x] 9.3 Component tests for each status and section
  - _Requirements: 6.1, 6.2, 6.3, 6.4, 6.5_

- [x] 10. Add approval tokens
  - [x] 10.1 Add `POST /tokens`, `GET /tokens` and `DELETE /tokens/{id}` to
    `api/openapi.yaml`
  - [x] 10.2 Add `TokenStore`, `IssueToken` and `VerifyApproval` with the
    conditional `UseToken` update
  - [x] 10.3 Handler tests for 201, 204, 400 and 403, and a test that no
    response but the 201 holds a secret
  - [x] 10.4 `rapid` property test: no token is accepted after expiry,
    revocation or its last use
  - _Requirements: 7.1, 7.2, 7.3, 7.4, 7.5, 10.2_

- [x] 11. Add the MCP write tools and the tokens page
  - [x] 11.1 Add `start_run` and `approve_run` to `internal/mcp`, with the
    `approval_required` error and `approvedVia` (hand-written in
    `internal/mcp/write_tools.go`, not generated; the acting granter and
    `token:<id>` travel in the context via `api.WithActingPerson`)
  - [x] 11.2 Add the `/tokens` page that shows the secret once
  - [x] 11.3 Tool tests with fake handlers, and page tests
  - [x] 11.4 Wire `mcp.WriteTools` into `cmd/mcp` with the full run deps
    and its IAM (`dynamodb:UpdateItem` on the control table only), and store
    `approvedVia` (from `api.ReadActingVia`, else `person`) on the run item
  - _Requirements: 8.1, 8.2, 8.3, 8.4_

- [x] 11a. Add demo mode and the GUI guide
  - [x] 11a.1 Add `make web-demo`: Vite dev server on 127.0.0.1:5173 with
    `msw` browser handlers backed by the committed fixtures; a "Demo data"
    banner; handlers excluded from the production build, with a test
    (`make build-web` fails if `web/dist` holds the mock handlers; the
    worker file lives in `web/demo-public/`, used only in demo mode)
  - [x] 11a.2 Add Playwright tests that walk all 8 stages in demo mode, run
    them in `make check` (`make test-e2e`; set `CEAP_CHROMIUM_PATH` when
    the Playwright browser download is blocked)
  - [x] 11a.3 Add `make web-screenshots` and `docs/06-gui-guide.md` with one
    section and screenshot per stage, plus a test that every stage has its
    screenshot
  _Requirements: 9.1, 9.2, 9.3, 9.4, 9.5, 10.6_

- [x] 12. Final checkpoint
  - [x] 12.1 `make check` green with coverage at or above 80% for
    `services/internal`, `jobs/src` and `web/src`
  - [ ] 12.2 Add the Playwright tests in `web/e2e/` and the token smoke test
    to `make smoke STAGE=dev`, and run them (written: `web/e2e/dev.spec.ts`
    with `playwright.dev.config.ts`, and `services/smoke/tokens_test.go`;
    not run: no AWS account in this environment)
  - [x] 12.3 Self-review against `code-standards.md`
  - _Requirements: 10.1, 10.3, 10.4, 10.6_

## Notes

- Depends on milestone 9 for `cmd/mcp` and the read tools, on milestone 11
  for the hold config and readout section, and on milestone 12 for the fix
  and route configs and readout section. Pages for stages 1 to 8 use the
  routes from milestones 1 to 8.
- Milestone 9 ships the read tools only; this milestone adds the two write
  tools.
- Later work can add scheduled runs and automatic approval inside budgets.
  Any budget change will still need a person.

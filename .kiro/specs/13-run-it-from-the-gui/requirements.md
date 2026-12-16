# Requirements Document

## Introduction

After this milestone, a user can do every onboarding stage in a web GUI:
sign in, connect data, confirm its meaning, set a goal, preview, connect
actions, approve and read results. A person can also grant an AI agent a
scoped approval token, so that the agent can start or approve a run through
the MCP tools `start_run` and `approve_run`. The GUI calls only the REST API,
so it adds no new business logic. Out of scope: deploying CEAP from the GUI,
scheduled runs, automatic approval without a person, and editing raw SQL in
the browser.

## Glossary

- **Stage:** one of the 8 onboarding steps in `docs/03-customer-journey.md`.
- **Approval token:** a secret a person creates for an agent. It names one
  program, the write tools it allows, a use count and an expiry time.
- **Granter:** the person who created an approval token. The agent acts on
  the granter's behalf.

## Requirements

### Requirement 1: Host the GUI and sign in

**User Story:** As a customer, I want to open CEAP in a browser and sign in,
so that I can work without the CLI.

#### Acceptance Criteria

1. THE System SHALL serve the GUI from the `ceap-<stage>-web` stack: a
   private S3 bucket behind CloudFront with origin access control.
2. WHEN a signed-out user opens the GUI, THE System SHALL redirect to the
   Cognito hosted UI and return with the authorization code flow and PKCE.
3. THE System SHALL keep tokens in memory only, never in local storage.
4. THE System SHALL send the headers `Content-Security-Policy`,
   `Strict-Transport-Security` and `X-Content-Type-Options` on every page.
5. THE System SHALL allow CORS on the HTTP API only for the CloudFront
   domain of the same stage.
6. WHEN the user signs in, THE System SHALL show `GET /health` stage data.

### Requirement 2: Connect and understand data

**User Story:** As a customer, I want to upload a file and confirm what its
columns mean, so that CEAP reads my data correctly.

#### Acceptance Criteria

1. WHEN the user drops a CSV or Parquet file, THE System SHALL call
   `POST /datasets`, upload to the presigned POST and show the status until
   `READY` or `FAILED`.
2. THE System SHALL list datasets from `GET /datasets`.
3. WHEN a dataset is `READY`, THE System SHALL show the column profile and
   the proposed entity key, time column and PII columns.
4. WHEN the user saves the column table, THE System SHALL call
   `PATCH /datasets/{id}/schema` and show the confirmed status.
5. THE System SHALL hide the values of PII columns in every view.

### Requirement 3: Set a goal

**User Story:** As a customer, I want to pick a template or type a goal and
see the program as a form and as YAML, so that I understand what will run.

#### Acceptance Criteria

1. WHEN the user picks a template or types a goal, THE System SHALL call
   `POST /programs/draft` and show the draft as a form and as YAML side by
   side.
2. WHEN the user edits the form, THE System SHALL update the YAML, and the
   other way round, within 300 ms.
3. WHEN the user saves, THE System SHALL call `POST /programs` and show each
   validation problem next to its field.
4. THE System SHALL list programs from `GET /programs`.

### Requirement 4: Preview before anything runs

**User Story:** As a customer, I want a dry run in the GUI, so that I see
the size and cost of my gaps before any action.

#### Acceptance Criteria

1. WHEN the user clicks Preview, THE System SHALL call
   `POST /programs/{id}/preview` and show gaps, eligibility removals, the
   chosen action per kind, holdout, budget use and estimated cost.
2. WHILE a preview runs, THE System SHALL poll `GET /runs/{id}` every 5
   seconds and show its status.
3. THE System SHALL warn for each disabled executor, with its reason.

### Requirement 5: Connect actions

**User Story:** As a customer, I want to set up each action kind in one
place, so that I can see which ones work before I approve.

#### Acceptance Criteria

1. THE System SHALL show forms for the `ask`, `hold`, `fix` and `route`
   executor configs and send them with `PUT /programs/{id}/actions`.
   The `hold` form sends the `hold` field of that route (task 7.5).
2. WHEN the response arrives, THE System SHALL show `enabled` and `reason`
   per executor, and the test call result.
3. THE System SHALL show secret fields as write-only and display
   `secretSet` instead of the value.
4. WHEN the user changes a budget or the holdout, THE System SHALL save a
   new program version with `POST /programs`.
5. WHEN the user changes the approvers, THE System SHALL save them in the
   `ask` config with `PUT /programs/{id}/actions`.

### Requirement 6: Approve and read results

**User Story:** As an approver, I want to approve a run and read its
readout, so that I control what CEAP does and see what it achieved.

#### Acceptance Criteria

1. WHEN a run is `awaiting_approval`, THE System SHALL show the preview
   totals and Approve and Reject buttons.
2. WHEN the user approves or rejects, THE System SHALL call
   `POST /runs/{id}/approve` and show the new status.
3. IF the user is not an approver, THEN THE System SHALL disable both
   buttons and show the 403 reason.
4. THE System SHALL show runs of a program from `GET /programs/{id}/runs`.
5. THE System SHALL show the readout from `GET /programs/{id}/readout`,
   including the model, hold and fix sections when present.

### Requirement 7: Grant an agent an approval token

**User Story:** As an approver, I want to give an agent a narrow token, so
that it can start or approve runs for me without my password.

#### Acceptance Criteria

1. WHEN an approver calls `POST /tokens` with a program, tools, a use count
   from 1 to 10 and an expiry from 1 to 72 hours, THE System SHALL return
   status 201 with the token secret once.
2. THE System SHALL store only the SHA-256 hash of the secret.
3. THE System SHALL list the granter's tokens with `GET /tokens`, without
   secrets, and revoke one with `DELETE /tokens/{id}` with status 204.
4. IF the granter is not an approver of the program, THEN THE System SHALL
   return status 403.
5. THE System SHALL never let a token change executor configs, budgets,
   datasets or other tokens.

### Requirement 8: Start and approve runs from an agent

**User Story:** As an agent user, I want the agent to start and approve a
run with my token, so that routine runs need no click.

#### Acceptance Criteria

1. THE System SHALL add the MCP write tools `start_run` and `approve_run`,
   mapped to `POST /programs/{id}/runs` and `POST /runs/{id}/approve`.
2. WHEN a write tool is called with a valid token that covers the program
   and the tool, THE System SHALL perform the call, use one count and
   record `approvedBy` as the granter with `via: token:<id>`.
3. IF the token is missing, wrong, expired, revoked or used up, THEN THE
   System SHALL refuse the call with the MCP error code `approval_required`.
4. IF the granter is no longer an approver, THEN THE System SHALL refuse
   the call.

### Requirement 9: Try the GUI without AWS, and a user guide

**User Story:** As a new customer, I want to click through the whole GUI on
my laptop before I deploy anything, and read a guide that shows each screen,
so that I know what CEAP does before it touches my AWS account.

#### Acceptance Criteria

1. WHEN a developer runs `make web-demo`, THE System SHALL start the GUI on
   `http://127.0.0.1:5173` with a mock API (`msw` in the browser) that serves
   the committed fixtures, with no AWS account and no network calls.
2. THE System SHALL let the demo walk all 8 stages of
   `docs/03-customer-journey.md` for the catalog-fill and review-request
   programs, and SHALL label every screen "Demo data" while in demo mode.
3. THE System SHALL never ship demo mode in the deployed web stack: the
   build for `make deploy` SHALL exclude the mock handlers.
4. THE System SHALL include `docs/06-gui-guide.md`: one section per stage
   with what the user does, what they see, and a screenshot of the demo
   taken by Playwright (`make web-screenshots`), plus a "Deploy and use it
   for real" section that links the deploy steps in the README.
5. WHEN the GUI changes a screen, THE System SHALL keep the guide's
   screenshots current: `make web-screenshots` rewrites them, and a test
   SHALL fail if a stage in the guide has no screenshot file.

### Requirement 10: Tests and quality gates

**User Story:** As a maintainer, I want the GUI and token flow tested, so
that the milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have `vitest` tests with Testing Library and `msw` for
   every page and form, and Go unit tests for `internal/platform/api` (tokens, list
   routes) and `internal/platform/mcp` (write tools).
2. THE System SHALL have a `rapid` property test that a token is never
   accepted after expiry, revocation or its last use.
3. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`, and for `web/src`.
4. THE System SHALL pass `eslint` with `max-depth: 4`, `golangci-lint` and
   `tsc --noEmit`; `make check` SHALL include `make test-web`.
5. THE System SHALL have CDK assertion tests for the `ceap-<stage>-web`
   stack and the web app client, and pass `cdk-nag`.
6. THE System SHALL run the Playwright tests against `make web-demo` in
   `make check`, so the GUI is tested end to end without AWS.
7. WHEN `make smoke STAGE=dev` runs, THE System SHALL run the GUI end to end
   on the dev stage from upload to readout, and approve one run through
   `approve_run` with a token.

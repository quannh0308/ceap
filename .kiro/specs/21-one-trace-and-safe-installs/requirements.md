# Requirements Document

## Introduction

After this milestone, one id follows a request through every service,
every app is checked against the app contract in CI, and a failed install
undoes what it already did. Out of scope: metrics dashboards beyond one
CloudWatch dashboard per stage.

## Glossary

- **Trace id:** the X-Ray trace id, also written as `traceId` in every log
  line and sent to apps in the `X-Ceap-Trace` header.
- **Saga:** an install as ordered steps, each with an undo step.

## Requirements

### Requirement 1: One trace across services

**User Story:** As an operator, I want to follow one action from the API
to the outside service, so that I can find where it failed.

#### Acceptance Criteria

1. THE API, proposer, arbiter, executor, scorer, worker and app Lambdas
   SHALL have X-Ray active tracing; Step Functions SHALL have tracing on.
2. EVERY log line SHALL be JSON with `traceId`, `runId` and `actionId`
   when known.
3. THE executor and worker SHALL send `X-Ceap-Trace` to apps, and the
   appkit SHALL log it.
4. THE stage SHALL have one CloudWatch dashboard: requests, errors and
   p95 latency per service, queue depth, DLQ size and app call outcomes.
5. THE run page SHALL link to the trace of the run in the console.

### Requirement 2: Contract tests for every app

**User Story:** As an app author, I want a test kit for the app contract,
so that I know my app works before install.

#### Acceptance Criteria

1. THE repo SHALL ship `appkit/contracttest`, a Go test kit that checks
   signature checks, idempotency, the reply schema, the 64 KB limit, the
   allowed hosts and time limits against an app endpoint or handler.
2. CI SHALL run the kit against every first-party app.
3. `docs/08-app-store.md` SHALL tell external app authors how to run it.

### Requirement 3: Install as a saga

**User Story:** As an approver, I want a failed install to leave nothing
behind, so that a retry starts clean.

#### Acceptance Criteria

1. THE install SHALL run as steps: record the install as `installing`,
   create the stack, store secrets, mark `installed`; each step SHALL have
   an undo step.
2. WHEN a step fails, THE System SHALL run the undo steps in reverse order
   and mark the install `failed` with the step and reason.
3. A test SHALL fail each step in turn and check that no install item,
   stack or secret is left.

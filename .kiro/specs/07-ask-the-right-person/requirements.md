# Requirements Document

## Introduction

After this milestone, a user can connect the Ask executor to a program, start
a run, approve it, and have CEAP send asks by email, SMS or webhook within the
program's budgets. CEAP chooses one action per gap by expected value minus
cost, arbitrates budgets across all programs in one shared step, and captures
each answer as a result. The review request program on Olist and the ask
fallback of catalog fill both work end to end. Holdout assignment and the
readout come in milestone 8, model scores in milestone 10.

## Glossary

- **Executor config:** the stored settings for one action kind in one
  program: channel settings, contact source and approvers.
- **Expected value (EV):** `p_success * 1.0 - cost` for one action on one gap.
- **Budget key:** one daily counter the arbiter checks, such as asks to one person.
- **Answer token:** a signed, expiring string in each ask that lets a person
  answer without signing in.

## Requirements

### Requirement 1: Connect the Ask executor

**User Story:** As a program owner, I want to connect my email domain, SMS
topic or webhook to a program, so that CEAP can reach the right person.

#### Acceptance Criteria

1. WHEN `PUT /programs/{id}/actions` receives an executor config for `ask`,
   THE System SHALL store it as item `PROGRAM#<id>` / `EXECUTOR#ask` and
   return status 200 with the stored config.
2. WHEN the config is stored, THE System SHALL make one test call per channel:
   SES identity status for `email`, SNS topic attributes for `sms`, and a
   signed `ceap.test` POST for `webhook` that must return 2xx within 5 s.
3. IF a test call fails, THEN THE System SHALL store the channel with
   `enabled: false` and the failure reason, and return status 200 with the
   reason in the response.
4. WHEN the request contains a webhook secret, THE System SHALL store it in
   Secrets Manager under `ceap/<stage>/program/<id>/webhook` and SHALL never
   return it; reads show `secretSet: true`.
5. IF the config names an approver that is not a user in the Cognito pool,
   THEN THE System SHALL return status 400 with code `unknown_approver`.

### Requirement 2: Choose one action per gap

**User Story:** As a program owner, I want CEAP to pick the cheapest action
that works for each gap, so that people are asked only when a fill will not do.

#### Acceptance Criteria

1. THE System SHALL compute EV for every declared action whose executor is
   enabled, from the milestone 5 estimator, the `min_confidence`
   fall-through from milestone 6 for `auto_fill`, and `expected_response`
   (default 0.2) for `ask`.
2. THE System SHALL choose the action with the highest EV, and break ties by
   the order of `actions` in the spec.
3. IF no action has an EV above 0, THEN THE System SHALL record kind `none`
   for the gap and send nothing.
4. THE System SHALL store on each Action item the chosen kind, its EV parts
   (`pSuccess`, `cost`) and every action it considered with its EV and the
   reason it was not chosen.
5. THE System SHALL accept the optional action fields `cost` (0 to 1) and
   `expected_response` (0 to 1) in the program spec, and apply the default
   costs 0.01 for `auto_fill` and 0.1 for `ask` (with the default
   `expected_response` of 0.2, a cost of 0.3 would give every ask a negative
   EV, so no ask would ever be sent).

### Requirement 3: Arbitrate budgets across programs

**User Story:** As a data owner, I want one shared budget step for all
programs, so that no person is asked more often than I allow.

#### Acceptance Criteria

1. THE System SHALL check every `ask` action against `asks_per_person_per_day`
   (shared key, default 1), `asks_per_owner_per_day` (per program) and any
   other declared ask budget, counted per UTC day.
2. WHEN an action fits every budget key, THE System SHALL increment all keys
   in one DynamoDB transaction and mark the action `allowed`.
3. IF any key is at its cap, THEN THE System SHALL increment no key and mark
   the action `deferred` with the name of the full key.
4. THE System SHALL arbitrate the actions of one batch in order of program
   `priority`, then EV, both highest first.
5. THE System SHALL never let a budget counter exceed its cap, also when
   several arbiter invocations run at the same time.
6. THE System SHALL drop gaps whose person has an opt-out for this program or
   for all programs before arbitration.

### Requirement 4: Start, approve and track a run

**User Story:** As an approver, I want to approve the first run of a program,
so that nothing reaches a person before I have checked it.

#### Acceptance Criteria

1. WHEN `POST /programs/{id}/runs` is called, THE System SHALL create a Run
   item with mode `live`, start the run workflow, emit `RunStarted` and
   return status 201 with the run id.
2. IF the program version has no approved run yet, THEN THE System SHALL put
   the run in status `awaiting_approval` before any action is executed.
3. WHEN `POST /runs/{id}/approve` receives `decision: approve` from a pool
   user who is in the config's approvers list, when one is set, THE System SHALL resume the workflow and record the
   approver and time on the Run item.
4. IF the caller is not an approver, THEN THE System SHALL return status 403
   with code `not_an_approver`; IF the run is not awaiting approval, THEN
   THE System SHALL return status 409 with code `not_awaiting_approval`.
5. WHEN the decision is `reject`, THE System SHALL end the run with status
   `rejected` and execute no action.
6. WHEN `GET /runs/{id}` is called, THE System SHALL return the status, the
   approver, and counts of gaps, kind `none`, `allowed`, `deferred`, `executed`,
   `failed` and answered actions.
7. THE System SHALL emit `GapsFound`, `ActionsChosen`, `ActionsArbitrated` and
   `RunCompleted` on bus `ceap-<stage>` with the run id and the counts.
8. WHEN `ceap run start|approve|status <id>` runs, THE System SHALL call the
   matching route and print the result.

### Requirement 5: Send asks

**User Story:** As a program owner, I want each ask sent once on the right
channel, so that people get one clear message.

#### Acceptance Criteria

1. WHEN an `allowed` ask is executed, THE System SHALL resolve the address
   from the executor config's contact source and send the program template
   with an answer link and an opt-out link.
2. THE System SHALL send at most one message per action id, also when the
   executor is invoked again for the same action.
3. IF a send fails with a throttle, a 429 or a 5xx, THEN THE System SHALL
   retry up to 3 times with backoff of 1 s, 2 s and 4 s plus jitter, then mark
   the action `failed`.
4. IF a webhook returns a 4xx other than 429, THEN THE System SHALL mark the
   action `failed` with no retry.
5. THE System SHALL sign each webhook body with HMAC-SHA256 over
   `<timestamp>.<body>` in header `X-Ceap-Signature`, with `X-Ceap-Timestamp`.
6. WHEN an action is sent or fails, THE System SHALL write an action record
   with `dry_run` false to the Iceberg table `actions` and emit
   `ActionExecuted`.

### Requirement 6: Capture answers

**User Story:** As a person who got an ask, I want to answer in one step, so
that my answer reaches the program without an account.

#### Acceptance Criteria

1. WHEN `GET /answer?token=<t>` is called with a valid token, THE System SHALL
   return an HTML page with one form that posts to `/results`.
2. WHEN `POST /results` receives a valid token and kind `answer`, THE System
   SHALL store item `RUN#<runId>` / `ACTION#<actionId>#RESULT`, write it to the Iceberg table `results`, emit
   `ResultCaptured` and return status 201.
3. IF the token signature is wrong, THEN THE System SHALL return status 401
   with code `invalid_token`; IF it is past its 14-day expiry, THEN status
   410 with code `token_expired`.
4. IF the action already has a result, THEN THE System SHALL keep the first
   result and return status 409 with code `already_answered`.
5. WHEN the kind is `opt_out`, THE System SHALL store item `OPTOUT#<person>`
   with sort key `PROGRAM#<id>` or `ALL`, and return status 201.

### Requirement 7: Tests and quality gates

**User Story:** As the maintainer, I want this milestone covered by tests and
lint, so that budgets and sends stay correct as programs grow.

#### Acceptance Criteria

1. THE System SHALL have table tests for `internal/act/chooser`,
   `internal/act/arbiter`, `internal/act/executor/ask`, `internal/act/result`, the new
   handlers, the CLI commands and the CDK resources added here.
2. THE System SHALL have the property test "budgets never exceed caps": for
   any caps and any interleaving of concurrent arbitration calls, no counter
   ends above its cap.
3. THE System SHALL have property tests for one send per action id and for
   first-answer-wins.
4. THE System SHALL keep line coverage at 80% or more for `services/internal`
   and pass lint with nesting of 4 or less and functions of 40 lines or less.
5. WHEN `make smoke STAGE=dev` runs, THE System SHALL run review request on
   the Olist fixture with SES mailbox simulator addresses, approve it, check
   that `executed` equals the capped count, post one answer and find it in
   `results`.

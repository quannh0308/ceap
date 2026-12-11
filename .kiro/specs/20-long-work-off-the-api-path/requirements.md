# Requirements Document

## Introduction

After this milestone, a connector run or any long app call no longer has
to finish inside the API Lambda's 29 seconds. The API accepts the request,
answers 202 with a run id, and a worker does the work from a queue. Out of
scope: tracing (milestone 21).

## Glossary

- **Work item:** one message on the work queue: kind (`connector_run`,
  `app_call`), ids, idempotency key, attempt.
- **Worker:** the Lambda `ceap-<stage>-worker` that reads the work queue.

## Requirements

### Requirement 1: Accept now, work later

**User Story:** As a user, I want a large file to be pulled without a
timeout, so that connectors work for real data.

#### Acceptance Criteria

1. `POST /apps/{id}/connectors/{datasetId}/runs` SHALL answer 202 with a
   connector run id and status `queued`.
2. THE Scheduler target for connector schedules SHALL put a work item on
   the queue instead of calling the API Lambda.
3. THE connector run SHALL move through `queued`, `running`, `uploaded` or
   `failed`, readable from `GET /datasets/{id}` and a new
   `GET /connector-runs/{id}`.

### Requirement 2: Safe retries

#### Acceptance Criteria

1. THE work queue SHALL redrive a message at most 3 times, then move it to
   a dead-letter queue.
2. THE worker SHALL keep the one-run-per-dataset lock from milestone 16
   and the idempotency key from milestone 19.
3. A message in the dead-letter queue SHALL mark its connector run
   `failed` with reason `gave_up_after_retries` and raise a CloudWatch
   alarm.

### Requirement 3: Time limits

#### Acceptance Criteria

1. THE worker SHALL allow an app call up to 10 minutes; the app Lambda
   timeout SHALL be raised to match for connector apps only.
2. THE GUI SHALL show a queued or running connector run and refresh it
   until it ends.

### Requirement 4: Proof

#### Acceptance Criteria

1. THE dev smoke SHALL pull the full UCI Online Retail II CSV (about 1
   million rows, served from the repo's release asset or a public URL on
   the allowed host) through `csv-url-connector` to READY.
2. A test SHALL show that a message delivered twice gives one dataset
   version.

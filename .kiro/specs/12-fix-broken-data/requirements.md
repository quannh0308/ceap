# Requirements Document

## Introduction

After this milestone, a user can run the data fix program on NYC taxi trip
data. CEAP finds a daily partition that is missing or too small, reruns the
Glue job that loads it, and routes the gap to its owner when the rerun
fails. Route can call a signed webhook or a tool on another MCP server, such
as `create_issue`, with no custom connector code. The readout shows the time
to fix against the holdout. Out of scope: Enrich, fixes other than a job
rerun, and the GUI pages for these executors, which come in milestone 13.

## Glossary

- **Broken partition:** a daily partition of `ds_taxi_trips` that is
  missing, or has fewer than 50% of the rows of the trailing 7-day median.
- **Rerun:** one new run of a Glue job for one partition day, started by a
  Fix action.
- **Route:** an action that hands a gap to a human work queue through a
  webhook or an MCP tool.
- **Target MCP server:** another MCP server that CEAP calls as a client.
- **Time to fix:** hours from the run that found a gap to the run that sees
  it closed.

## Requirements

### Requirement 1: Define the data fix program

**User Story:** As a data engineer, I want a data fix program in plain YAML,
so that I can watch a table and fix it without new code.

#### Acceptance Criteria

1. THE System SHALL ship `programs/data-fix/program.yaml` and `gaps.sql`
   on dataset `taxi_trips` (Iceberg table `ds_taxi_trips`) with subject
   `partition_day`.
2. THE System SHALL accept a `fix` action with the fields `job`,
   `max_attempts` (1 to 3) and `arguments`.
3. THE System SHALL accept a `route` action with `mode` set to `webhook` or
   `mcp`, and for `mcp` the fields `server`, `tool` and `arguments`.
4. IF `fix.job` does not start with `ceap-<stage>-`, THEN THE System SHALL
   reject the spec with status 422 and the code `job_not_allowed`.

### Requirement 2: Find broken partitions

**User Story:** As a data engineer, I want missing and short partitions
found each day, so that I learn about them before users do.

#### Acceptance Criteria

1. WHEN a data-fix run starts, THE System SHALL check the last 14 partition
   days of `ds_taxi_trips`.
2. THE System SHALL report a gap with reason `missing` for each day with no
   rows, and `short` for each day below 50% of the trailing 7-day median.
3. WHEN the same day is run twice on the same data, THE System SHALL find
   the same gaps.

### Requirement 3: Rerun the job once per gap

**User Story:** As a data engineer, I want exactly one rerun per broken
partition, so that retries never start duplicate jobs.

#### Acceptance Criteria

1. WHEN a Fix action is executed, THE System SHALL start the program's Glue
   job with the arguments `--partition_day` and `--ceap_action_id`.
2. WHEN the same Fix action is executed again, or a later run finds the
   same gap during an attempt, THE System SHALL return the existing job run
   id and start no new run.
3. THE System SHALL write the partition with an Iceberg overwrite, so that a
   rerun of the same day gives the same rows.
4. THE System SHALL limit reruns to 2 running at once and 10 per day for
   all programs together.
5. IF a rerun budget is full, THEN THE System SHALL leave the gap for the
   next run and log the reason `rerun_budget_full`.

### Requirement 4: Capture job results

**User Story:** As a data engineer, I want the rerun outcome captured, so
that CEAP knows whether the gap closed.

#### Acceptance Criteria

1. WHEN Glue reports a job state of `SUCCEEDED`, `FAILED`, `TIMEOUT` or
   `STOPPED` for a CEAP rerun, THE System SHALL write a Result and emit
   `ResultCaptured`.
2. WHEN a rerun fails and attempts remain, THE System SHALL start one more
   rerun.
3. WHEN a rerun fails and no attempts remain, THE System SHALL choose the
   next action in the program, which is Route.
4. WHEN a rerun ends, THE System SHALL free its slot in the running budget.

### Requirement 5: Route a gap to its owner

**User Story:** As a table owner, I want a ticket or a webhook call when
CEAP cannot fix my table, so that a person picks it up.

#### Acceptance Criteria

1. WHEN mode is `webhook`, THE System SHALL post the gap as JSON with an
   HMAC-SHA256 signature in the header `X-Ceap-Signature`.
2. WHEN mode is `mcp`, THE System SHALL call the named tool on the target
   MCP server over Streamable HTTP, with arguments rendered from the gap.
3. IF the tool is not in the executor's `allowedTools`, THEN THE System
   SHALL refuse the call and mark the action failed.
4. IF the call fails, THEN THE System SHALL retry 3 times with backoff of
   1, 4 and 16 seconds, then mark the action failed.
5. THE System SHALL route each gap at most once per day.

### Requirement 6: Connect the new executors

**User Story:** As an operator, I want to test Fix and Route when I connect
them, so that a broken connection never fails silently.

#### Acceptance Criteria

1. WHEN `PUT /programs/{id}/actions` sets a `fix` config, THE System SHALL
   check that the job exists and return status 200 with `enabled: true`.
2. WHEN it sets a `route` config, THE System SHALL send a test call: a
   signed `{"test": true}` for a webhook, or `tools/list` for MCP.
3. IF a test call fails, THEN THE System SHALL save the executor as
   disabled and return the reason in the response.
4. THE System SHALL store webhook and MCP secrets in Secrets Manager under
   the stage prefix and never return them.

### Requirement 7: Measure time to fix

**User Story:** As a data engineer, I want to see how fast gaps close, so
that I can tell whether CEAP saves time.

#### Acceptance Criteria

1. THE System SHALL report the median and p90 time to fix for treated and
   held-out gaps in `GET /programs/{id}/readout`.
2. THE System SHALL report how many gaps Fix closed, Route closed and stay
   open.

### Requirement 8: Tests and quality gates

**User Story:** As a maintainer, I want Fix and Route fully tested, so that
the milestone keeps the quality bar.

#### Acceptance Criteria

1. THE System SHALL have unit tests for `internal/act/executor/fix`,
   `internal/act/executor/route`, `internal/act/arbiter`, `internal/act/result`,
   `internal/platform/api`, `ceap_jobs.gaps` and `ceap_jobs.data`.
2. THE System SHALL have a `rapid` property test that executing the same
   Fix action any number of times starts at most one job run per attempt.
3. THE System SHALL have a `hypothesis` property test that loading the same
   partition twice gives the same rows.
4. THE System SHALL keep line coverage at or above 80% for
   `services/internal` and `jobs/src`.
5. THE System SHALL pass the lint rules in `code-standards.md`, including
   at most 4 levels of nesting.
6. THE System SHALL have CDK assertion tests for the taxi load job, the Glue
   state rule and the test webhook, and pass `cdk-nag`.
7. WHEN `make smoke STAGE=dev` runs, THE System SHALL fix one dropped
   fixture partition by a rerun, and route one unfixable day to the test
   webhook.

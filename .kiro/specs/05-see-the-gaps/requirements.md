# Requirements Document

## Introduction

After this milestone, a user can start a dry run of a stored program and see
its gaps before anything runs. CEAP runs the program's gap SQL over the
dataset as of one day, applies eligibility, proposes one action per gap and
shows the totals, the budget use, a holdout estimate and the estimated cost.
This preview is the first moment of value for a customer. Executing actions,
enforcing budgets and assigning the real holdout are out of scope; they come
in milestones 6, 7 and 8.

## Glossary

- **Dry run:** a run with mode `dry_run` that finds gaps and proposes
  actions but executes nothing.
- **Run day:** the date a run reads data up to, as `yyyy-mm-dd`.
- **Gap id:** a stable id for one gap, derived from program, subject and
  field.
- **Proposed action:** the action kind the chooser picks for a gap in a dry
  run.
- **Estimator:** code that says, for one action kind and one gap, whether
  the action applies, its confidence and its cost.
- **Preview:** the totals and a sample of gaps that a dry run returns.

## Requirements

### Requirement 1: Start a dry run

**User Story:** As a data owner, I want to start a dry run with one call, so
that I can see my gaps without risk.

#### Acceptance Criteria

1. WHEN `POST /programs/{id}/preview` is called, THE System SHALL create a
   Run item with mode `dry_run` and status `running`, start the run workflow
   and return status 202 with the run id.
2. WHEN the body names no version or run day, THE System SHALL use the
   latest program version and the current UTC date.
3. THE System SHALL record on the run the dataset version it reads: the
   latest version with a `CONFIRMED` schema ingested on or before the run
   day.
4. IF the program or version does not exist, THEN THE System SHALL return
   status 404 with code `program_not_found`.
5. IF a dry run for the same program version and run day is already
   `running`, THEN THE System SHALL return status 409 with code
   `run_in_progress` and that run's id.
6. THE System SHALL emit `RunStarted` with the run id, program, version,
   mode and run day.

### Requirement 2: Find the gaps

**User Story:** As a data owner, I want CEAP to run my gap SQL over my data,
so that I see the real size of the gap.

#### Acceptance Criteria

1. WHEN the gap job runs, THE System SHALL replace `{{dataset}}` with
   `ceap.ds_<dataset>` limited to the run's dataset version and to
   `_ingest_day` on or before the run day, and
   `{{run_day}}` with the run day.
2. IF the SQL output has no `subject` or `field` column, or an exclude
   column that is not boolean, THEN THE System SHALL fail the run with code
   `bad_gap_output`.
3. THE System SHALL keep one row per gap id, where the gap id is the first 16
   hex characters of SHA-256 over program, subject and field.
4. THE System SHALL write the gaps to the Iceberg table `gaps`, replacing any
   earlier rows for the same run id.
5. WHEN the job finishes, THE System SHALL emit `GapsFound` with the count
   of gaps and of distinct subjects.

### Requirement 3: Apply eligibility

**User Story:** As a data owner, I want gaps I must not act on removed, so
that the preview counts only gaps CEAP may close.

#### Acceptance Criteria

1. WHEN a gap has true in any column named in `eligibility.exclude`, THE
   System SHALL mark it not eligible with the reason `exclude:<name>`.
2. WHEN `eligibility.cooldown_days` is N above 0, THE System SHALL mark a
   gap not eligible with the reason `cooldown` if the `actions` table holds
   an executed action for the same program and subject in the N days before
   the run day.
3. THE System SHALL keep not-eligible gaps in `gaps` with their reason, and
   count them per reason in the preview.

### Requirement 4: Propose an action per gap

**User Story:** As a data owner, I want to see which action CEAP would take
for each gap, so that I can judge the plan before it runs.

#### Acceptance Criteria

1. WHEN the chooser runs, THE System SHALL, for each eligible gap, ask the
   estimator of each action in spec order and propose the first one that
   applies.
2. WHEN no action applies, THE System SHALL propose `none` for that gap.
3. WHEN an action kind has no executor yet, THE System SHALL propose it with
   the note `executor_missing` and count it apart.
4. THE System SHALL write each proposal to the Iceberg table `actions` with
   `dry_run` set to true, and SHALL NOT write any Action item to DynamoDB.
5. WHEN the chooser finishes, THE System SHALL emit `ActionsChosen` with the
   count per kind.
6. IF a run has more than 100,000 eligible gaps, THEN THE System SHALL fail
   the run with code `too_many_gaps`.

### Requirement 5: Show the preview

**User Story:** As a data owner, I want a short preview with totals, budget
use and cost, so that I can decide whether to go on.

#### Acceptance Criteria

1. WHEN `GET /runs/{id}` is called for a finished dry run, THE System SHALL
   return gaps found, distinct subjects, eligible gaps, eligible subjects,
   not-eligible gap counts per reason, proposed counts per kind, holdout
   estimate and estimated cost.
2. THE System SHALL compute the holdout estimate as eligible subjects times
   `holdout`, rounded to a whole number, and label it an estimate.
3. WHEN a budget key caps the proposed kind, THE System SHALL show the
   proposed count, the daily cap and the days needed at that cap.
4. THE System SHALL compute estimated cost from the Glue job DPU-seconds and
   the Athena bytes scanned, in US dollars to 2 decimals, and the count of
   paid API calls.
5. THE System SHALL return a sample of at most 20 gaps, sorted by gap id,
   with subject, field, eligibility and proposed kind.
6. IF the run is not found, THEN THE System SHALL return status 404 with
   code `run_not_found`.
7. WHEN `ceap preview <program>` runs, THE System SHALL start a dry run,
   wait until it ends and print the preview as text lines.

### Requirement 6: Finish or fail the run

**User Story:** As a data owner, I want a clear end state for every run, so
that I know whether to trust the preview.

#### Acceptance Criteria

1. WHEN all steps succeed, THE System SHALL set the run status to
   `succeeded`, set `finishedAt` and emit `RunCompleted`.
2. IF any step fails, THEN THE System SHALL set the status to `failed` with
   an error code and message, and emit `RunCompleted` with that status.
3. IF a run does not finish within 30 minutes, THEN THE System SHALL fail it
   with code `timeout`.

### Requirement 7: Tests and quality gates

**User Story:** As the maintainer, I want this milestone covered by tests and
lint, so that the preview numbers can be trusted.

#### Acceptance Criteria

1. THE System SHALL have unit tests for the gap SQL runner, eligibility, the
   chooser, preview totals, the routes, the CLI and the workflow definition.
2. THE System SHALL have the property test "the same day gives the same
   gaps": for any fixture and run day, two runs on the same dataset version
   give the same set of gap ids and eligibility.
3. THE System SHALL keep line coverage at 80% or more for `services/internal`
   and `jobs/src`.
4. THE System SHALL pass `golangci-lint` and `ruff` with nesting of 4 or less.
5. THE System SHALL have CDK assertion tests for the state machine, the Glue
   job and the Firehose stream, and pass `cdk-nag`.
6. WHEN `make smoke STAGE=dev` runs, THE System SHALL run a dry run of
   catalog-fill on the catalog fixture and check that the gap count equals
   the fixture's known count.
